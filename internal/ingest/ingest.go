// Package ingest consome evt.> do JetStream e grava no Postgres em lote.
// Idempotente: reentregas não duplicam (ON CONFLICT). Resolve identidade LID ↔ número
// usando chat_aliases, então a mesma pessoa nunca vira dois chats.
package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/wosch/wosch-wa/internal/bus"
	"github.com/wosch/wosch-wa/internal/domain"
	"github.com/wosch/wosch-wa/internal/logs"
)

type Ingestor struct {
	pool *pgxpool.Pool
	bus  *bus.Bus
	logs *logs.Writer

	cacheMu sync.Mutex
	cache   map[int]map[string]int64 // instancia -> jid -> chat_id
	cached  int
}

func New(pool *pgxpool.Pool, b *bus.Bus, lw *logs.Writer) *Ingestor {
	return &Ingestor{pool: pool, bus: b, logs: lw, cache: map[int]map[string]int64{}}
}

func (in *Ingestor) Run(ctx context.Context) error {
	cons, err := in.bus.JS.CreateOrUpdateConsumer(ctx, bus.StreamEvents, jetstream.ConsumerConfig{
		Durable:       "ingestor",
		FilterSubject: "evt.>",
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       2 * time.Minute,
		MaxAckPending: 5000,
		MaxDeliver:    10,
	})
	if err != nil {
		return err
	}
	go func() {
		for ctx.Err() == nil {
			batch, err := cons.Fetch(200, jetstream.FetchMaxWait(time.Second))
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					time.Sleep(time.Second)
				}
				continue
			}
			for msg := range batch.Messages() {
				if err := in.handle(ctx, msg.Data()); err != nil {
					slog.Error("ingestor", "subject", msg.Subject(), "err", err)
					_ = msg.NakWithDelay(5 * time.Second)
					continue
				}
				_ = msg.Ack()
			}
		}
	}()
	slog.Info("ingestor iniciado")
	return nil
}

func (in *Ingestor) handle(ctx context.Context, raw []byte) error {
	var env domain.Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil // lixo: descarta
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	switch env.Type {
	case domain.EvtMessagesUpsert:
		var msgs []domain.Message
		if json.Unmarshal(env.Data, &msgs) == nil {
			return in.messages(ctx, env.Instance, msgs)
		}
	case domain.EvtMessagesStatus:
		var st domain.MessageStatus
		if json.Unmarshal(env.Data, &st) == nil && len(st.IDs) > 0 {
			_, err := in.pool.Exec(ctx, `UPDATE messages SET status=GREATEST(COALESCE(status,0),$3)
				WHERE instance_id=$1 AND wa_id=ANY($2) AND from_me`, env.Instance, st.IDs, st.Status)
			return err
		}
	case domain.EvtChatsUpsert:
		var chats []domain.Chat
		if json.Unmarshal(env.Data, &chats) == nil {
			return in.chats(ctx, env.Instance, chats)
		}
	case domain.EvtContactsUpsert:
		var cs []domain.Contact
		if json.Unmarshal(env.Data, &cs) == nil {
			return in.contacts(ctx, env.Instance, cs)
		}
	case domain.EvtLIDMapping:
		var ms []domain.LIDMapping
		if json.Unmarshal(env.Data, &ms) == nil {
			return in.mappings(ctx, env.Instance, ms)
		}
	case domain.EvtGroupsUpsert:
		var gs []domain.Group
		if json.Unmarshal(env.Data, &gs) == nil {
			return in.groups(ctx, env.Instance, gs)
		}
	case domain.EvtLabelsEdit:
		var l domain.Label
		if json.Unmarshal(env.Data, &l) == nil {
			_, err := in.pool.Exec(ctx, `INSERT INTO labels (instance_id, wa_label_id, name, color, deleted) VALUES ($1,$2,$3,$4,$5)
				ON CONFLICT (instance_id, wa_label_id) DO UPDATE SET name=EXCLUDED.name, color=EXCLUDED.color, deleted=EXCLUDED.deleted`,
				env.Instance, l.ID, l.Name, l.Color, l.Deleted)
			return err
		}
	case domain.EvtChatsState:
		var st domain.ChatState
		if json.Unmarshal(env.Data, &st) == nil {
			return in.chatState(ctx, env.Instance, st)
		}
	case domain.EvtPicture:
		var p domain.PictureUpdate
		if json.Unmarshal(env.Data, &p) == nil {
			_, err := in.pool.Exec(ctx, `DELETE FROM avatars WHERE instance_id=$1 AND jid=$2`, env.Instance, p.JID)
			return err
		}
	case domain.EvtLabelsAssoc:
		var a domain.LabelAssoc
		if json.Unmarshal(env.Data, &a) == nil {
			return in.labelAssoc(ctx, env.Instance, a)
		}
	}
	return nil
}

// ---------- resolução de identidade ----------

func kindOf(jid string) int {
	switch {
	case strings.HasSuffix(jid, "@g.us"):
		return 2
	case strings.HasSuffix(jid, "@newsletter"):
		return 3
	case strings.HasSuffix(jid, "@broadcast"):
		return 4
	}
	return 1
}

func userOf(jid string) string {
	if i := strings.IndexByte(jid, '@'); i > 0 {
		return jid[:i]
	}
	return jid
}

func (in *Ingestor) cacheGet(inst int, jid string) (int64, bool) {
	in.cacheMu.Lock()
	defer in.cacheMu.Unlock()
	id, ok := in.cache[inst][jid]
	return id, ok
}

func (in *Ingestor) cachePut(inst int, jid string, id int64) {
	in.cacheMu.Lock()
	defer in.cacheMu.Unlock()
	if in.cached > 300000 {
		in.cache, in.cached = map[int]map[string]int64{}, 0
	}
	if in.cache[inst] == nil {
		in.cache[inst] = map[string]int64{}
	}
	in.cache[inst][jid] = id
	in.cached++
}

func (in *Ingestor) cacheReset(inst int) {
	in.cacheMu.Lock()
	delete(in.cache, inst)
	in.cacheMu.Unlock()
}

type chatRef struct {
	JID   string
	Alt   string
	Name  string
	Group bool
}

// resolveChats devolve chat_id para cada JID pedido, criando chats e aliases quando necessário.
func (in *Ingestor) resolveChats(ctx context.Context, inst int, refs []chatRef) (map[string]int64, error) {
	out := map[string]int64{}
	var missing []chatRef
	for _, r := range refs {
		if id, ok := in.cacheGet(inst, r.JID); ok {
			out[r.JID] = id
			if r.Alt != "" {
				if _, ok := in.cacheGet(inst, r.Alt); !ok {
					missing = append(missing, r) // precisa gravar o alias novo
				}
			}
			continue
		}
		missing = append(missing, r)
	}
	if len(missing) == 0 {
		return out, nil
	}
	keys := map[string]bool{}
	for _, r := range missing {
		keys[r.JID] = true
		if r.Alt != "" {
			keys[r.Alt] = true
		}
	}
	list := make([]string, 0, len(keys))
	for k := range keys {
		list = append(list, k)
	}
	// mapeamentos LID <-> número conhecidos
	mapped := map[string]string{}
	rows, err := in.pool.Query(ctx, `SELECT lid, pn FROM lid_map WHERE instance_id=$1 AND (lid=ANY($2) OR pn=ANY($2))`, inst, list)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var l, p string
		if rows.Scan(&l, &p) == nil {
			mapped[l], mapped[p] = p, l
			if !keys[l] {
				keys[l] = true
				list = append(list, l)
			}
			if !keys[p] {
				keys[p] = true
				list = append(list, p)
			}
		}
	}
	rows.Close()
	aliases := map[string]int64{}
	rows, err = in.pool.Query(ctx, `SELECT jid, chat_id FROM chat_aliases WHERE instance_id=$1 AND jid=ANY($2)`, inst, list)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var j string
		var id int64
		if rows.Scan(&j, &id) == nil {
			aliases[j] = id
		}
	}
	rows.Close()

	for _, r := range missing {
		cands := []string{r.JID}
		if r.Alt != "" && r.Alt != r.JID {
			cands = append(cands, r.Alt)
		}
		for _, c := range append([]string{}, cands...) {
			if m, ok := mapped[c]; ok && m != "" {
				cands = append(cands, m)
			}
		}
		var chatID int64
		for _, c := range cands {
			if id, ok := aliases[c]; ok {
				chatID = id
				break
			}
		}
		if chatID == 0 {
			canonical, lid, phone := r.JID, "", ""
			for _, c := range cands {
				if strings.HasSuffix(c, "@s.whatsapp.net") {
					canonical, phone = c, userOf(c)
				} else if strings.HasSuffix(c, "@lid") {
					lid = c
				}
			}
			err := in.pool.QueryRow(ctx, `INSERT INTO chats (instance_id, jid, lid, phone, kind, name) VALUES ($1,$2,NULLIF($3,''),NULLIF($4,''),$5,NULLIF($6,''))
				ON CONFLICT (instance_id, jid) DO UPDATE SET updated_at=now() RETURNING id`,
				inst, canonical, lid, phone, kindOf(canonical), r.Name).Scan(&chatID)
			if err != nil {
				return nil, fmt.Errorf("criar chat %s: %w", canonical, err)
			}
		}
		for _, c := range cands {
			if _, ok := aliases[c]; !ok {
				if _, err := in.pool.Exec(ctx, `INSERT INTO chat_aliases (instance_id, jid, chat_id) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, inst, c, chatID); err != nil {
					return nil, err
				}
				aliases[c] = chatID
			}
			in.cachePut(inst, c, chatID)
		}
		out[r.JID] = chatID
	}
	return out, nil
}

// ---------- mensagens ----------

func preview(m domain.Message) string {
	if m.Body != "" {
		r := []rune(m.Body)
		if len(r) > 120 {
			r = r[:120]
		}
		return string(r)
	}
	switch m.Type {
	case "image":
		return "📷 Imagem"
	case "video":
		return "🎥 Vídeo"
	case "audio":
		return "🎤 Áudio"
	case "document":
		return "📄 Documento"
	case "sticker":
		return "Figurinha"
	}
	return m.Type
}

func (in *Ingestor) messages(ctx context.Context, inst int, msgs []domain.Message) error {
	if len(msgs) == 0 {
		return nil
	}
	refs := make([]chatRef, 0, len(msgs))
	seen := map[string]bool{}
	for _, m := range msgs {
		if !seen[m.ChatJID] {
			seen[m.ChatJID] = true
			refs = append(refs, chatRef{JID: m.ChatJID, Alt: m.ChatAlt, Group: m.IsGroup})
		}
	}
	chatIDs, err := in.resolveChats(ctx, inst, refs)
	if err != nil {
		return err
	}

	var (
		chatCol, statusCol                                      []*int64
		waCol, senderCol, phoneCol, typeCol, bodyCol, quotedCol []*string
		fromMeCol                                               []bool
		tsCol                                                   []time.Time
		mediaCol                                                [][]byte
		mentionCol                                              []*string
		rawCol                                                  [][]byte
	)
	type last struct {
		ts      time.Time
		preview string
		in      int
		fromMe  bool
		history bool
	}
	lastByChat := map[int64]*last{}
	str := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	for _, m := range msgs {
		cid := chatIDs[m.ChatJID]
		switch m.Type {
		case "revoke":
			if _, err := in.pool.Exec(ctx, `UPDATE messages SET deleted=true WHERE instance_id=$1 AND wa_id=$2`, inst, m.RevokeOf); err != nil {
				return err
			}
			continue
		case "edit":
			if _, err := in.pool.Exec(ctx, `UPDATE messages SET body=$3, edited=true WHERE instance_id=$1 AND wa_id=$2`, inst, m.EditOf, m.Body); err != nil {
				return err
			}
			continue
		}
		c := cid
		chatCol = append(chatCol, &c)
		waCol = append(waCol, str(m.WaID))
		senderCol = append(senderCol, str(m.SenderJID))
		phoneCol = append(phoneCol, str(m.SenderPhone))
		fromMeCol = append(fromMeCol, m.FromMe)
		tsCol = append(tsCol, m.TS)
		typeCol = append(typeCol, str(m.Type))
		bodyCol = append(bodyCol, str(m.Body))
		quoted := m.QuotedID
		if m.ReactionTo != "" {
			quoted = m.ReactionTo
		}
		quotedCol = append(quotedCol, str(quoted))
		var media []byte
		if m.Media != nil {
			media, _ = json.Marshal(m.Media)
		}
		mediaCol = append(mediaCol, media)
		if len(m.Mentions) > 0 {
			mentionCol = append(mentionCol, ptrStr(strings.Join(m.Mentions, ",")))
		} else {
			mentionCol = append(mentionCol, nil)
		}
		rawCol = append(rawCol, m.Raw)
		if m.FromMe {
			st := int64(1)
			statusCol = append(statusCol, &st)
		} else {
			statusCol = append(statusCol, nil)
		}
		if m.Type == "reaction" || m.Type == "poll_vote" {
			continue
		}
		l := lastByChat[cid]
		if l == nil {
			l = &last{history: m.FromHistory}
			lastByChat[cid] = l
		}
		if !m.FromMe && !m.FromHistory {
			l.in++
		}
		if !m.TS.Before(l.ts) {
			l.ts, l.preview, l.fromMe = m.TS, preview(m), m.FromMe
		}
	}
	if len(waCol) > 0 {
		_, err = in.pool.Exec(ctx, `INSERT INTO messages (instance_id, chat_id, wa_id, sender_jid, sender_phone, from_me, ts, type, body, quoted_wa_id, media, raw, status, mentions)
			SELECT $1, c, w, s, p, f, t, ty, b, q, m::jsonb, r, st, string_to_array(mn, ',')
			FROM unnest($2::bigint[], $3::text[], $4::text[], $5::text[], $6::bool[], $7::timestamptz[], $8::text[], $9::text[], $10::text[], $11::text[], $12::bytea[], $13::smallint[], $14::text[])
			AS x(c, w, s, p, f, t, ty, b, q, m, r, st, mn)
			ON CONFLICT DO NOTHING`,
			inst, chatCol, waCol, senderCol, phoneCol, fromMeCol, tsCol, typeCol, bodyCol, quotedCol, bytesToText(mediaCol), rawCol, statusCol, mentionCol)
		if err != nil {
			return fmt.Errorf("inserir mensagens: %w", err)
		}
	}
	// atualiza a lista de conversas (desnormalizado para a listagem ser O(chats))
	if len(lastByChat) > 0 {
		ids := make([]int64, 0, len(lastByChat))
		tss := make([]time.Time, 0, len(lastByChat))
		pvs := make([]string, 0, len(lastByChat))
		ins := make([]int32, 0, len(lastByChat))
		fms := make([]bool, 0, len(lastByChat))
		for id, l := range lastByChat {
			ids, tss, pvs, ins, fms = append(ids, id), append(tss, l.ts), append(pvs, l.preview), append(ins, int32(l.in)), append(fms, l.fromMe && !l.history)
		}
		_, err = in.pool.Exec(ctx, `UPDATE chats c SET
				last_preview = CASE WHEN c.last_message_ts IS NULL OR x.t >= c.last_message_ts THEN x.p ELSE c.last_preview END,
				last_message_ts = GREATEST(c.last_message_ts, x.t),
				unread_count = CASE WHEN x.fm THEN 0 ELSE c.unread_count + x.n END,
				updated_at = now()
			FROM unnest($2::bigint[], $3::timestamptz[], $4::text[], $5::int[], $6::bool[]) AS x(id, t, p, n, fm)
			WHERE c.instance_id=$1 AND c.id=x.id`, inst, ids, tss, pvs, ins, fms)
		if err != nil {
			return fmt.Errorf("atualizar chats: %w", err)
		}
	}
	return nil
}

func bytesToText(in [][]byte) []*string {
	out := make([]*string, len(in))
	for i, b := range in {
		if len(b) > 0 {
			s := string(b)
			out[i] = &s
		}
	}
	return out
}

// ---------- chats ----------

func (in *Ingestor) chats(ctx context.Context, inst int, chats []domain.Chat) error {
	refs := make([]chatRef, 0, len(chats))
	for _, c := range chats {
		alt := c.LID
		if c.Phone != "" && !strings.HasSuffix(c.JID, "@s.whatsapp.net") {
			alt = c.Phone + "@s.whatsapp.net"
		}
		if alt == c.JID {
			alt = ""
		}
		refs = append(refs, chatRef{JID: c.JID, Alt: alt, Name: c.Name})
	}
	ids, err := in.resolveChats(ctx, inst, refs)
	if err != nil {
		return err
	}
	b := &pgx.Batch{}
	for _, c := range chats {
		b.Queue(`UPDATE chats SET name=COALESCE(NULLIF($3,''), name), unread_count=$4, archived=$5, pinned=$6, muted_until=$7,
			last_message_ts=GREATEST(last_message_ts, $8), lid=COALESCE(lid, NULLIF($9,'')), phone=COALESCE(phone, NULLIF($10,'')), updated_at=now()
			WHERE instance_id=$1 AND id=$2`, inst, ids[c.JID], c.Name, c.Unread, c.Archived, c.Pinned, c.MutedUntil, c.LastTS, c.LID, c.Phone)
	}
	return in.pool.SendBatch(ctx, b).Close()
}

// ---------- contatos ----------

func (in *Ingestor) contacts(ctx context.Context, inst int, cs []domain.Contact) error {
	if len(cs) == 0 {
		return nil
	}
	// completa números via lid_map
	var lids []string
	for _, c := range cs {
		if c.LID != "" && c.Phone == "" {
			lids = append(lids, c.LID)
		}
	}
	mapped := map[string]string{}
	if len(lids) > 0 {
		rows, err := in.pool.Query(ctx, `SELECT lid, pn FROM lid_map WHERE instance_id=$1 AND lid=ANY($2)`, inst, lids)
		if err != nil {
			return err
		}
		for rows.Next() {
			var l, p string
			if rows.Scan(&l, &p) == nil {
				mapped[l] = p
			}
		}
		rows.Close()
	}
	// dedup no lote por JID canônico (ON CONFLICT não aceita a mesma linha duas vezes)
	merged := map[string]*domain.Contact{}
	order := []string{}
	for i := range cs {
		c := cs[i]
		if pn, ok := mapped[c.LID]; ok && c.Phone == "" {
			c.Phone = userOf(pn)
			c.JID = pn
			if c.Source == 0 {
				c.Source = domain.SrcHistory
			}
		}
		if c.Phone != "" {
			c.JID = c.Phone + "@s.whatsapp.net"
		}
		if c.JID == "" {
			continue
		}
		if prev, ok := merged[c.JID]; ok {
			mergeContact(prev, &c)
			continue
		}
		cc := c
		merged[c.JID] = &cc
		order = append(order, c.JID)
	}
	for _, j := range order {
		c := merged[j]
		if err := in.upsertContact(ctx, inst, c); err != nil {
			slog.Warn("contato ignorado", "instance", inst, "jid", c.JID, "err", err)
		}
	}
	return nil
}

func mergeContact(dst, src *domain.Contact) {
	if dst.LID == "" {
		dst.LID = src.LID
	}
	if dst.Phone == "" {
		dst.Phone = src.Phone
	}
	if src.SavedName != "" {
		dst.SavedName = src.SavedName
	}
	if src.PushName != "" {
		dst.PushName = src.PushName
	}
	if src.BusinessName != "" {
		dst.BusinessName = src.BusinessName
	}
	if src.PhoneMasked != "" {
		dst.PhoneMasked = src.PhoneMasked
	}
	if src.Username != "" {
		dst.Username = src.Username
	}
	dst.InAddressBook = dst.InAddressBook || src.InAddressBook
}

func (in *Ingestor) upsertContact(ctx context.Context, inst int, c *domain.Contact) error {
	tx, err := in.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if c.LID != "" {
		// já existe outra linha com este LID? (ex.: registro só-LID antes de conhecermos o número)
		var otherJID string
		var saved, push, biz *string
		err := tx.QueryRow(ctx, `SELECT jid, saved_name, push_name, business_name FROM contacts WHERE instance_id=$1 AND lid=$2`, inst, c.LID).Scan(&otherJID, &saved, &push, &biz)
		if err == nil && otherJID != c.JID {
			if c.Phone == "" {
				c.JID = otherJID // usa a linha existente
			} else {
				// funde a linha só-LID na linha do número
				if c.SavedName == "" && saved != nil {
					c.SavedName = *saved
				}
				if c.PushName == "" && push != nil {
					c.PushName = *push
				}
				if c.BusinessName == "" && biz != nil {
					c.BusinessName = *biz
				}
				if _, err := tx.Exec(ctx, `DELETE FROM contacts WHERE instance_id=$1 AND jid=$2`, inst, otherJID); err != nil {
					return err
				}
			}
		}
	}
	var src *int
	if c.Phone != "" && c.Source > 0 {
		src = &c.Source
	}
	_, err = tx.Exec(ctx, `INSERT INTO contacts (instance_id, jid, lid, phone, phone_masked, phone_source, saved_name, push_name, business_name, username, in_address_book)
		VALUES ($1,$2,NULLIF($3,''),NULLIF($4,''),NULLIF($5,''),$6,NULLIF($7,''),NULLIF($8,''),NULLIF($9,''),NULLIF($10,''),$11)
		ON CONFLICT (instance_id, jid) DO UPDATE SET
			lid = COALESCE(EXCLUDED.lid, contacts.lid),
			phone = COALESCE(EXCLUDED.phone, contacts.phone),
			phone_masked = COALESCE(EXCLUDED.phone_masked, contacts.phone_masked),
			phone_source = COALESCE(contacts.phone_source, EXCLUDED.phone_source),
			saved_name = COALESCE(EXCLUDED.saved_name, contacts.saved_name),
			push_name = COALESCE(EXCLUDED.push_name, contacts.push_name),
			business_name = COALESCE(EXCLUDED.business_name, contacts.business_name),
			username = COALESCE(EXCLUDED.username, contacts.username),
			in_address_book = contacts.in_address_book OR EXCLUDED.in_address_book,
			updated_at = now()`,
		inst, c.JID, c.LID, c.Phone, c.PhoneMasked, src, c.SavedName, c.PushName, c.BusinessName, c.Username, c.InAddressBook)
	if err != nil {
		return err
	}
	// nome do chat privado acompanha o nome salvo na agenda
	name := c.SavedName
	if name == "" {
		name = c.PushName
	}
	if name != "" {
		_, _ = tx.Exec(ctx, `UPDATE chats SET name=$3 WHERE instance_id=$1 AND id=(SELECT chat_id FROM chat_aliases WHERE instance_id=$1 AND jid=$2) AND (name IS NULL OR $4)`,
			inst, c.JID, name, c.SavedName != "")
	}
	return tx.Commit(ctx)
}

// ---------- mapeamentos LID <-> número ----------

func (in *Ingestor) mappings(ctx context.Context, inst int, ms []domain.LIDMapping) error {
	if len(ms) == 0 {
		return nil
	}
	uniq := map[string]domain.LIDMapping{}
	for _, m := range ms {
		if m.LID != "" && m.PN != "" {
			uniq[m.LID] = m
		}
	}
	lids, pns, srcs := make([]string, 0, len(uniq)), make([]string, 0, len(uniq)), make([]int16, 0, len(uniq))
	for _, m := range uniq {
		lids, pns, srcs = append(lids, m.LID), append(pns, m.PN), append(srcs, int16(m.Source))
	}
	rows, err := in.pool.Query(ctx, `INSERT INTO lid_map (instance_id, lid, pn, source)
		SELECT $1, l, p, s FROM unnest($2::text[], $3::text[], $4::smallint[]) AS x(l, p, s)
		ON CONFLICT (instance_id, lid) DO UPDATE SET pn=EXCLUDED.pn WHERE lid_map.pn <> EXCLUDED.pn
		RETURNING lid, pn, source`, inst, lids, pns, srcs)
	if err != nil {
		return err
	}
	var changed []domain.LIDMapping
	for rows.Next() {
		var m domain.LIDMapping
		var src int16
		if rows.Scan(&m.LID, &m.PN, &src) == nil {
			m.Source = int(src)
			changed = append(changed, m)
		}
	}
	rows.Close()
	if len(changed) == 0 {
		return nil
	}
	cl, cp := make([]string, len(changed)), make([]string, len(changed))
	cs := make([]int16, len(changed))
	for i, m := range changed {
		cl[i], cp[i], cs[i] = m.LID, m.PN, int16(m.Source)
	}

	// contatos só-LID viram contatos com número (quando não há linha do número ainda)
	if _, err := in.pool.Exec(ctx, `UPDATE contacts c SET jid=x.p, phone=split_part(x.p,'@',1), phone_source=x.s, lid=x.l, updated_at=now()
		FROM unnest($2::text[], $3::text[], $4::smallint[]) AS x(l, p, s)
		WHERE c.instance_id=$1 AND c.jid=x.l
		AND NOT EXISTS (SELECT 1 FROM contacts c2 WHERE c2.instance_id=$1 AND c2.jid=x.p)`, inst, cl, cp, cs); err != nil {
		return err
	}
	// linha só-LID e linha do número coexistem: funde
	rows, err = in.pool.Query(ctx, `SELECT x.l, x.p FROM unnest($2::text[], $3::text[]) AS x(l, p)
		WHERE EXISTS (SELECT 1 FROM contacts WHERE instance_id=$1 AND jid=x.l) AND EXISTS (SELECT 1 FROM contacts WHERE instance_id=$1 AND jid=x.p)`, inst, cl, cp)
	if err != nil {
		return err
	}
	var dup [][2]string
	for rows.Next() {
		var l, p string
		if rows.Scan(&l, &p) == nil {
			dup = append(dup, [2]string{l, p})
		}
	}
	rows.Close()
	for _, d := range dup {
		_, _ = in.pool.Exec(ctx, `WITH old AS (DELETE FROM contacts WHERE instance_id=$1 AND jid=$2 RETURNING saved_name, push_name, business_name)
			UPDATE contacts c SET lid=$2, saved_name=COALESCE(c.saved_name, old.saved_name), push_name=COALESCE(c.push_name, old.push_name),
			business_name=COALESCE(c.business_name, old.business_name), updated_at=now() FROM old WHERE c.instance_id=$1 AND c.jid=$3`, inst, d[0], d[1])
	}
	// contatos com número ganham o LID
	_, _ = in.pool.Exec(ctx, `UPDATE contacts c SET lid=x.l, updated_at=now() FROM unnest($2::text[], $3::text[]) AS x(l, p)
		WHERE c.instance_id=$1 AND c.jid=x.p AND c.lid IS NULL
		AND NOT EXISTS (SELECT 1 FROM contacts c2 WHERE c2.instance_id=$1 AND c2.lid=x.l)`, inst, cl, cp)
	// participantes de grupo
	_, _ = in.pool.Exec(ctx, `UPDATE group_participants gp SET phone=split_part(x.p,'@',1)
		FROM unnest($2::text[], $3::text[]) AS x(l, p), chats c
		WHERE gp.chat_id=c.id AND c.instance_id=$1 AND gp.lid=x.l AND gp.phone IS NULL`, inst, cl, cp)

	return in.mergeChats(ctx, inst, changed)
}

// mergeChats garante um único chat por pessoa quando o mapeamento LID<->número aparece.
func (in *Ingestor) mergeChats(ctx context.Context, inst int, ms []domain.LIDMapping) error {
	all := make([]string, 0, len(ms)*2)
	for _, m := range ms {
		all = append(all, m.LID, m.PN)
	}
	aliases := map[string]int64{}
	rows, err := in.pool.Query(ctx, `SELECT jid, chat_id FROM chat_aliases WHERE instance_id=$1 AND jid=ANY($2)`, inst, all)
	if err != nil {
		return err
	}
	for rows.Next() {
		var j string
		var id int64
		if rows.Scan(&j, &id) == nil {
			aliases[j] = id
		}
	}
	rows.Close()
	touched := false
	for _, m := range ms {
		a, hasA := aliases[m.LID]
		b, hasB := aliases[m.PN]
		switch {
		case !hasA && !hasB:
			continue
		case hasA && !hasB:
			touched = true
			_, _ = in.pool.Exec(ctx, `INSERT INTO chat_aliases (instance_id, jid, chat_id) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, inst, m.PN, a)
			_, _ = in.pool.Exec(ctx, `UPDATE chats SET jid=$3, phone=split_part($3,'@',1), lid=$4, updated_at=now() WHERE instance_id=$1 AND id=$2
				AND NOT EXISTS (SELECT 1 FROM chats WHERE instance_id=$1 AND jid=$3)`, inst, a, m.PN, m.LID)
		case !hasA && hasB:
			touched = true
			_, _ = in.pool.Exec(ctx, `INSERT INTO chat_aliases (instance_id, jid, chat_id) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, inst, m.LID, b)
			_, _ = in.pool.Exec(ctx, `UPDATE chats SET lid=$3, updated_at=now() WHERE instance_id=$1 AND id=$2`, inst, b, m.LID)
		case a != b:
			touched = true
			if err := in.mergeTwoChats(ctx, inst, a, b, m); err != nil {
				in.logs.Event(inst, "error", "identity", "falha ao unir chats LID/número: "+err.Error(), map[string]any{"lid": m.LID, "pn": m.PN})
			} else {
				in.logs.Event(inst, "info", "identity", "chats unidos: "+m.LID+" → "+m.PN, nil)
			}
		}
	}
	if touched {
		in.cacheReset(inst)
	}
	return nil
}

// mergeTwoChats move tudo do chat LID (from) para o chat do número (to) e apaga o duplicado.
func (in *Ingestor) mergeTwoChats(ctx context.Context, inst int, from, to int64, m domain.LIDMapping) error {
	tx, err := in.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	stmts := []string{
		`DELETE FROM messages a WHERE a.instance_id=$1 AND a.chat_id=$2 AND EXISTS
			(SELECT 1 FROM messages b WHERE b.instance_id=$1 AND b.chat_id=$3 AND b.wa_id=a.wa_id AND b.from_me=a.from_me AND b.ts=a.ts)`,
		`UPDATE messages SET chat_id=$3 WHERE instance_id=$1 AND chat_id=$2`,
		`UPDATE chat_aliases SET chat_id=$3 WHERE instance_id=$1 AND chat_id=$2`,
		`INSERT INTO chat_labels (instance_id, label_id, chat_id) SELECT instance_id, label_id, $3 FROM chat_labels WHERE instance_id=$1 AND chat_id=$2 ON CONFLICT DO NOTHING`,
		`UPDATE chats t SET last_message_ts=GREATEST(t.last_message_ts, f.last_message_ts),
			last_preview=CASE WHEN f.last_message_ts > t.last_message_ts OR t.last_message_ts IS NULL THEN f.last_preview ELSE t.last_preview END,
			unread_count=t.unread_count+f.unread_count, name=COALESCE(t.name, f.name), lid=COALESCE(t.lid, f.lid)
			FROM chats f WHERE t.instance_id=$1 AND t.id=$3 AND f.id=$2`,
		`DELETE FROM chats WHERE instance_id=$1 AND id=$2`,
	}
	for _, q := range stmts {
		if _, err := tx.Exec(ctx, q, inst, from, to); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// ---------- grupos e etiquetas ----------

func (in *Ingestor) groups(ctx context.Context, inst int, gs []domain.Group) error {
	refs := make([]chatRef, 0, len(gs))
	for _, g := range gs {
		refs = append(refs, chatRef{JID: g.JID, Name: g.Name, Group: true})
	}
	ids, err := in.resolveChats(ctx, inst, refs)
	if err != nil {
		return err
	}
	var contacts []domain.Contact
	for _, g := range gs {
		id := ids[g.JID]
		b := &pgx.Batch{}
		b.Queue(`UPDATE chats SET name=COALESCE(NULLIF($3,''), name), participants=$4, updated_at=now() WHERE instance_id=$1 AND id=$2`, inst, id, g.Name, len(g.Participants))
		b.Queue(`DELETE FROM group_participants WHERE chat_id=$1`, id)
		for _, p := range g.Participants {
			b.Queue(`INSERT INTO group_participants (chat_id, jid, lid, phone, phone_masked, role) VALUES ($1,$2,NULLIF($3,''),NULLIF($4,''),NULLIF($5,''),$6) ON CONFLICT DO NOTHING`,
				id, p.JID, p.LID, p.Phone, p.PhoneMasked, p.Role)
			c := domain.Contact{JID: p.JID, LID: p.LID, Phone: p.Phone, PhoneMasked: p.PhoneMasked}
			if p.Phone != "" {
				c.Source = domain.SrcGroup
			}
			contacts = append(contacts, c)
		}
		if err := in.pool.SendBatch(ctx, b).Close(); err != nil {
			return err
		}
	}
	return in.contacts(ctx, inst, contacts)
}

func (in *Ingestor) labelAssoc(ctx context.Context, inst int, a domain.LabelAssoc) error {
	ids, err := in.resolveChats(ctx, inst, []chatRef{{JID: a.ChatJID}})
	if err != nil {
		return err
	}
	var labelID int64
	err = in.pool.QueryRow(ctx, `INSERT INTO labels (instance_id, wa_label_id, name) VALUES ($1,$2,$2)
		ON CONFLICT (instance_id, wa_label_id) DO UPDATE SET wa_label_id=EXCLUDED.wa_label_id RETURNING id`, inst, a.LabelID).Scan(&labelID)
	if err != nil {
		return err
	}
	if a.Labeled {
		_, err = in.pool.Exec(ctx, `INSERT INTO chat_labels (instance_id, label_id, chat_id) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, inst, labelID, ids[a.ChatJID])
	} else {
		_, err = in.pool.Exec(ctx, `DELETE FROM chat_labels WHERE instance_id=$1 AND label_id=$2 AND chat_id=$3`, inst, labelID, ids[a.ChatJID])
	}
	return err
}

func ptrStr(s string) *string { return &s }

// chatState aplica arquivar/fixar/silenciar/marcar como lida feitos em qualquer aparelho.
func (in *Ingestor) chatState(ctx context.Context, inst int, st domain.ChatState) error {
	ids, err := in.resolveChats(ctx, inst, []chatRef{{JID: st.ChatJID}})
	if err != nil {
		return err
	}
	id := ids[st.ChatJID]
	var unread *int
	if st.MarkedRead != nil {
		v := 0
		if !*st.MarkedRead {
			v = 1 // "marcar como não lida": WhatsApp mostra a bolinha
		}
		unread = &v
	}
	clearMute := st.Muted != nil && !*st.Muted
	_, err = in.pool.Exec(ctx, `UPDATE chats SET
		archived = COALESCE($3, archived),
		pinned = COALESCE($4, pinned),
		muted_until = CASE WHEN $6 THEN NULL ELSE COALESCE($5, muted_until) END,
		unread_count = CASE WHEN $7::int IS NULL THEN unread_count WHEN $7 = 0 THEN 0 ELSE GREATEST(unread_count, 1) END,
		updated_at = now()
		WHERE instance_id=$1 AND id=$2`, inst, id, st.Archived, st.Pinned, st.MutedUntil, clearMute, unread)
	return err
}
