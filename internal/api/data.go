package api

import (
	"context"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

func daysParam(r *http.Request) int {
	d, err := strconv.Atoi(r.URL.Query().Get("days"))
	if err != nil || d <= 0 {
		return 180
	}
	return min(d, 3650)
}

// ---------- chats ----------

type chatOut struct {
	ID          int64      `json:"id"`
	JID         string     `json:"jid"`
	LID         *string    `json:"lid"`
	Phone       *string    `json:"phone"`
	Kind        string     `json:"kind"`
	Name        *string    `json:"name"`
	LastTS      *time.Time `json:"last_message_at"`
	Preview     *string    `json:"last_message_preview"`
	Unread      int        `json:"unread_count"`
	Archived    bool       `json:"archived"`
	Pinned      bool       `json:"pinned"`
	MutedUntil  *time.Time `json:"muted_until"`
	Participant *int       `json:"participants"`
	Labels      []string   `json:"labels"`
	AvatarURL   string     `json:"avatar_url"`
	Muted       bool       `json:"muted"`
}

var kindNames = map[int16]string{1: "private", 2: "group", 3: "channel", 4: "broadcast"}
var kindCodes = map[string]int{"private": 1, "group": 2, "channel": 3, "broadcast": 4}

const chatCols = `c.id, c.jid, c.lid, c.phone, c.kind, c.name, c.last_message_ts, c.last_preview, c.unread_count, c.archived, c.pinned, c.muted_until, c.participants,
	COALESCE((SELECT array_agg(l.name) FROM chat_labels cl JOIN labels l ON l.id=cl.label_id WHERE cl.instance_id=c.instance_id AND cl.chat_id=c.id), '{}')`

func scanChat(row pgx.Row) (*chatOut, error) {
	var c chatOut
	var kind int16
	err := row.Scan(&c.ID, &c.JID, &c.LID, &c.Phone, &kind, &c.Name, &c.LastTS, &c.Preview, &c.Unread, &c.Archived, &c.Pinned, &c.MutedUntil, &c.Participant, &c.Labels)
	c.Kind = kindNames[kind]
	c.Muted = c.MutedUntil != nil && c.MutedUntil.After(time.Now())
	return &c, err
}

func (s *Server) listChats(w http.ResponseWriter, r *http.Request) {
	inst := instID(r)
	q := r.URL.Query()
	limit := limitParam(r, 50, 500)
	args := []any{inst, time.Now().AddDate(0, 0, -daysParam(r))}
	where := `c.instance_id=$1 AND c.last_message_ts >= $2`
	// kind aceita lista: private,group (padrão do painel em Conversas)
	if kq := q.Get("kind"); kq != "" {
		var kinds []int32
		for _, k := range strings.Split(kq, ",") {
			if v, ok := kindCodes[strings.TrimSpace(k)]; ok {
				kinds = append(kinds, int32(v))
			}
		}
		if len(kinds) > 0 {
			args = append(args, kinds)
			where += fmt.Sprintf(` AND c.kind=ANY($%d)`, len(args))
		}
	}
	if lbl := q.Get("label"); lbl != "" {
		args = append(args, lbl)
		where += fmt.Sprintf(` AND EXISTS (SELECT 1 FROM chat_labels cl JOIN labels l ON l.id=cl.label_id WHERE cl.instance_id=c.instance_id AND cl.chat_id=c.id AND (l.wa_label_id=$%d OR l.name=$%d))`, len(args), len(args))
	}
	if q.Get("unread") == "true" {
		where += ` AND c.unread_count > 0`
	}
	switch q.Get("state") {
	case "archived":
		where += ` AND c.archived`
	case "not_archived":
		where += ` AND NOT c.archived`
	case "pinned":
		where += ` AND c.pinned`
	case "muted":
		where += ` AND c.muted_until > now()`
	case "unread":
		where += ` AND c.unread_count > 0`
	}
	if search := strings.TrimSpace(q.Get("q")); search != "" {
		args = append(args, "%"+search+"%")
		where += fmt.Sprintf(` AND (c.name ILIKE $%d OR c.phone LIKE $%d OR c.jid LIKE $%d)`, len(args), len(args), len(args))
	}
	if ts, id, ok := decodeCursor(q.Get("cursor")); ok {
		args = append(args, ts, id)
		where += fmt.Sprintf(` AND (c.last_message_ts, c.id) < ($%d, $%d)`, len(args)-1, len(args))
	}
	args = append(args, limit+1)
	rows, err := s.pool.Query(r.Context(), `SELECT `+chatCols+` FROM chats c WHERE `+where+
		fmt.Sprintf(` ORDER BY c.last_message_ts DESC, c.id DESC LIMIT $%d`, len(args)), args...)
	if err != nil {
		dbErr(w, err)
		return
	}
	defer rows.Close()
	out := []*chatOut{}
	for rows.Next() {
		c, err := scanChat(rows)
		if err == nil {
			c.AvatarURL = avatarURL(inst, c.JID)
			out = append(out, c)
		}
	}
	var next *string
	if len(out) > limit {
		out = out[:limit]
		last := out[limit-1]
		next = ptr(encodeCursor(*last.LastTS, last.ID))
	}
	jids := make([]string, 0, len(out))
	for _, c := range out {
		jids = append(jids, c.JID)
	}
	s.prefetchAvatars(inst, jids)
	writeJSON(w, 200, page{Data: out, NextCursor: next})
}

func (s *Server) chatIDParam(r *http.Request) (int64, error) {
	raw := pathParam(r, "chatId")
	if id, err := strconv.ParseInt(raw, 10, 64); err == nil && len(raw) < 15 {
		return id, nil
	}
	// aceita também o JID (número, @lid, @g.us)
	jid := raw
	if !strings.Contains(jid, "@") {
		jid = onlyDigits(jid) + "@s.whatsapp.net"
	}
	var id int64
	err := s.pool.QueryRow(r.Context(), `SELECT chat_id FROM chat_aliases WHERE instance_id=$1 AND jid=$2`, instID(r), jid).Scan(&id)
	return id, err
}

func (s *Server) getChat(w http.ResponseWriter, r *http.Request) {
	cid, err := s.chatIDParam(r)
	if err != nil {
		dbErr(w, err)
		return
	}
	c, err := scanChat(s.pool.QueryRow(r.Context(), `SELECT `+chatCols+` FROM chats c WHERE c.instance_id=$1 AND c.id=$2`, instID(r), cid))
	if err != nil {
		dbErr(w, err)
		return
	}
	c.AvatarURL = avatarURL(instID(r), c.JID)
	out := map[string]any{"chat": c}
	if c.Kind == "group" {
		rows, err := s.pool.Query(r.Context(), `SELECT jid, lid, phone, phone_masked, role FROM group_participants WHERE chat_id=$1 ORDER BY role DESC, jid`, cid)
		if err == nil {
			defer rows.Close()
			ps := []map[string]any{}
			var keys []string
			for rows.Next() {
				var jid string
				var lid, phone, masked *string
				var role int16
				if rows.Scan(&jid, &lid, &phone, &masked, &role) == nil {
					ps = append(ps, map[string]any{"jid": jid, "lid": lid, "phone": phone, "phone_masked": masked, "role": []string{"member", "admin", "superadmin"}[role],
						"avatar_url": avatarURL(instID(r), jid)})
					keys = append(keys, jid)
					if lid != nil {
						keys = append(keys, *lid)
					}
				}
			}
			people := s.resolvePeople(r.Context(), instID(r), keys)
			for _, p := range ps {
				if who, ok := people[p["jid"].(string)]; ok {
					p["name"] = who.Name
					if p["phone"] == (*string)(nil) && who.Phone != nil {
						p["phone"] = who.Phone
					}
				}
			}
			out["participants"] = ps
		}
	}
	aliases := []string{}
	rows, _ := s.pool.Query(r.Context(), `SELECT jid FROM chat_aliases WHERE instance_id=$1 AND chat_id=$2`, instID(r), cid)
	for rows.Next() {
		var a string
		if rows.Scan(&a) == nil {
			aliases = append(aliases, a)
		}
	}
	rows.Close()
	out["aliases"] = aliases
	writeJSON(w, 200, out)
}

// ---------- mensagens ----------

type messageOut struct {
	ID          int64           `json:"id"`
	WaID        string          `json:"message_id"`
	ChatID      int64           `json:"chat_id"`
	ChatJID     string          `json:"chat_jid,omitempty"`
	SenderJID   *string         `json:"sender_jid"`
	SenderPhone *string         `json:"sender_phone"`
	FromMe      bool            `json:"from_me"`
	TS          time.Time       `json:"timestamp"`
	Type        string          `json:"type"`
	Body        *string         `json:"body"`
	Media       json.RawMessage `json:"media"`
	QuotedID    *string         `json:"quoted_id"`
	Status      *string         `json:"status"`
	Edited      bool            `json:"edited"`
	Deleted     bool            `json:"deleted"`
	SenderName  *string         `json:"sender_name"`
	Rendered    *string         `json:"body_rendered,omitempty"`
	Mentions    []person        `json:"mentions,omitempty"`
	mentionJIDs []string
}

var statusNames = map[int16]string{1: "sent", 2: "delivered", 3: "read", 4: "played"}

func scanMessage(row pgx.Row, withChat bool) (*messageOut, error) {
	var m messageOut
	var media []byte
	var st *int16
	dest := []any{&m.ID, &m.WaID, &m.ChatID, &m.SenderJID, &m.SenderPhone, &m.FromMe, &m.TS, &m.Type, &m.Body, &media, &m.QuotedID, &st, &m.Edited, &m.Deleted, &m.mentionJIDs}
	if withChat {
		dest = append(dest, &m.ChatJID)
	}
	if err := row.Scan(dest...); err != nil {
		return nil, err
	}
	if len(media) > 0 {
		m.Media = media
	}
	if st != nil {
		m.Status = ptr(statusNames[*st])
	}
	return &m, nil
}

const msgCols = `m.id, m.wa_id, m.chat_id, m.sender_jid, m.sender_phone, m.from_me, m.ts, m.type, m.body, m.media, m.quoted_wa_id, m.status, m.edited, m.deleted, m.mentions`

// enrichMessages preenche nome de quem enviou e troca @LID das menções por nome/número.
func (s *Server) enrichMessages(ctx context.Context, inst int, msgs []*messageOut) {
	var keys []string
	for _, m := range msgs {
		if m.SenderJID != nil && !m.FromMe {
			keys = append(keys, *m.SenderJID)
		}
		keys = append(keys, m.mentionJIDs...)
	}
	if len(keys) == 0 {
		return
	}
	people := s.resolvePeople(ctx, inst, keys)
	for _, m := range msgs {
		if m.SenderJID != nil && !m.FromMe {
			if p, ok := people[*m.SenderJID]; ok {
				m.SenderName = p.Name
				if m.SenderPhone == nil {
					m.SenderPhone = p.Phone
				}
			}
		}
		if len(m.mentionJIDs) > 0 && m.Body != nil {
			txt, list := renderMentions(*m.Body, m.mentionJIDs, people)
			m.Rendered, m.Mentions = &txt, list
		}
	}
}

func (s *Server) listMessages(w http.ResponseWriter, r *http.Request) {
	inst := instID(r)
	cid, err := s.chatIDParam(r)
	if err != nil {
		dbErr(w, err)
		return
	}
	limit := limitParam(r, 50, 500)
	args := []any{inst, cid, time.Now().AddDate(0, 0, -daysParam(r))}
	where := `m.instance_id=$1 AND m.chat_id=$2 AND m.ts >= $3`
	if ts, id, ok := decodeCursor(r.URL.Query().Get("cursor")); ok {
		args = append(args, ts, id)
		where += ` AND (m.ts, m.id) < ($4, $5)`
	}
	args = append(args, limit+1)
	rows, err := s.pool.Query(r.Context(), `SELECT `+msgCols+` FROM messages m WHERE `+where+
		fmt.Sprintf(` ORDER BY m.ts DESC, m.id DESC LIMIT $%d`, len(args)), args...)
	if err != nil {
		dbErr(w, err)
		return
	}
	defer rows.Close()
	out := []*messageOut{}
	for rows.Next() {
		if m, err := scanMessage(rows, false); err == nil {
			out = append(out, m)
		}
	}
	var next *string
	if len(out) > limit {
		out = out[:limit]
		next = ptr(encodeCursor(out[limit-1].TS, out[limit-1].ID))
	}
	s.enrichMessages(r.Context(), inst, out)
	writeJSON(w, 200, page{Data: out, NextCursor: next})
}

// listAllMessages percorre todas as mensagens da instância em ordem cronológica (sincronizar com CRM).
func (s *Server) listAllMessages(w http.ResponseWriter, r *http.Request) {
	inst := instID(r)
	limit := limitParam(r, 100, 1000)
	since := time.Now().AddDate(0, 0, -daysParam(r))
	if v := r.URL.Query().Get("since"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			since = t
		}
	}
	args := []any{inst, since}
	where := `m.instance_id=$1 AND m.ts >= $2`
	if ts, id, ok := decodeCursor(r.URL.Query().Get("cursor")); ok {
		args = append(args, ts, id)
		where += ` AND (m.ts, m.id) > ($3, $4)`
	}
	args = append(args, limit+1)
	rows, err := s.pool.Query(r.Context(), `SELECT `+msgCols+`, c.jid FROM messages m JOIN chats c ON c.id=m.chat_id WHERE `+where+
		fmt.Sprintf(` ORDER BY m.ts, m.id LIMIT $%d`, len(args)), args...)
	if err != nil {
		dbErr(w, err)
		return
	}
	defer rows.Close()
	out := []*messageOut{}
	for rows.Next() {
		if m, err := scanMessage(rows, true); err == nil {
			out = append(out, m)
		}
	}
	var next *string
	if len(out) > limit {
		out = out[:limit]
		next = ptr(encodeCursor(out[limit-1].TS, out[limit-1].ID))
	}
	s.enrichMessages(r.Context(), inst, out)
	writeJSON(w, 200, page{Data: out, NextCursor: next})
}

func (s *Server) downloadMedia(w http.ResponseWriter, r *http.Request) {
	inst := instID(r)
	var raw []byte
	var media []byte
	err := s.pool.QueryRow(r.Context(), `SELECT raw, media FROM messages WHERE instance_id=$1 AND wa_id=$2 ORDER BY ts DESC LIMIT 1`, inst, pathParam(r, "waId")).Scan(&raw, &media)
	if err != nil {
		dbErr(w, err)
		return
	}
	if len(raw) == 0 || len(media) == 0 {
		writeErr(w, 404, "no_media", "mensagem sem mídia ou sem dados brutos (store_raw desligado)")
		return
	}
	rep, err := s.bus.Command(r.Context(), inst, "download", map[string]any{"raw": raw}, 90*time.Second)
	if err != nil || !rep.OK {
		s.replyCmd(w, rep, err)
		return
	}
	var out struct {
		Base64 string `json:"base64"`
	}
	_ = json.Unmarshal(rep.Data, &out)
	data, _ := base64.StdEncoding.DecodeString(out.Base64)
	var meta struct {
		Mimetype string `json:"mimetype"`
		FileName string `json:"file_name"`
	}
	_ = json.Unmarshal(media, &meta)
	if meta.Mimetype != "" {
		w.Header().Set("Content-Type", strings.Split(meta.Mimetype, ";")[0])
	}
	if meta.FileName != "" {
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", meta.FileName))
	}
	_, _ = w.Write(data)
}

func (s *Server) requestHistory(w http.ResponseWriter, r *http.Request) {
	inst := instID(r)
	cid, err := s.chatIDParam(r)
	if err != nil {
		dbErr(w, err)
		return
	}
	var body struct {
		Count int `json:"count"`
	}
	_ = decode(r, &body)
	var jid, waID string
	var fromMe bool
	var ts time.Time
	err = s.pool.QueryRow(r.Context(), `SELECT c.jid, m.wa_id, m.from_me, m.ts FROM messages m JOIN chats c ON c.id=m.chat_id
		WHERE m.instance_id=$1 AND m.chat_id=$2 ORDER BY m.ts ASC, m.id ASC LIMIT 1`, inst, cid).Scan(&jid, &waID, &fromMe, &ts)
	if err != nil {
		writeErr(w, 404, "no_messages", "o chat precisa ter ao menos uma mensagem para pedir as anteriores")
		return
	}
	rep, err := s.bus.Command(r.Context(), inst, "sync.history", map[string]any{"chat_jid": jid, "oldest_id": waID, "oldest_from_me": fromMe,
		"oldest_ts": ts.Unix(), "count": body.Count}, 30*time.Second)
	s.replyCmd(w, rep, err)
}

// ---------- contatos, etiquetas, grupos ----------

type contactOut struct {
	ID            int64     `json:"id"`
	JID           string    `json:"jid"`
	LID           *string   `json:"lid"`
	Phone         *string   `json:"phone"`
	PhoneMasked   *string   `json:"phone_masked"`
	PhoneSource   *string   `json:"phone_source"`
	SavedName     *string   `json:"saved_name"`
	PushName      *string   `json:"push_name"`
	BusinessName  *string   `json:"business_name"`
	Username      *string   `json:"username"`
	InAddressBook bool      `json:"in_address_book"`
	UpdatedAt     time.Time `json:"updated_at"`
	AvatarURL     string    `json:"avatar_url"`
}

const contactCols = `id, jid, lid, phone, phone_masked, phone_source, saved_name, push_name, business_name, username, in_address_book, updated_at`

func scanContact(row pgx.Row) (*contactOut, error) {
	var c contactOut
	var src *int16
	err := row.Scan(&c.ID, &c.JID, &c.LID, &c.Phone, &c.PhoneMasked, &src, &c.SavedName, &c.PushName, &c.BusinessName, &c.Username, &c.InAddressBook, &c.UpdatedAt)
	if src != nil {
		c.PhoneSource = ptr(sourceName(int(*src)))
	} else if c.Phone != nil {
		c.PhoneSource = ptr("jid")
	}
	return &c, err
}

func sourceName(i int) string {
	return map[int]string{1: "address_book", 2: "history_sync", 3: "message", 4: "group", 5: "lookup", 6: "pairing"}[i]
}

func contactFilter(r *http.Request, args []any) (string, []any) {
	q := r.URL.Query()
	where := `instance_id=$1`
	switch q.Get("has_phone") {
	case "true":
		where += ` AND phone IS NOT NULL`
	case "false":
		where += ` AND phone IS NULL`
	}
	if q.Get("in_address_book") == "true" {
		where += ` AND in_address_book`
	}
	switch q.Get("origin") {
	case "interacted":
		where += ` AND ` + relevantSQL("contacts")
	case "passing":
		where += ` AND NOT ` + relevantSQL("contacts")
	}
	if search := strings.TrimSpace(q.Get("q")); search != "" {
		args = append(args, "%"+search+"%")
		n := len(args)
		where += fmt.Sprintf(` AND (saved_name ILIKE $%d OR push_name ILIKE $%d OR phone LIKE $%d OR jid LIKE $%d)`, n, n, n, n)
	}
	return where, args
}

func (s *Server) listContacts(w http.ResponseWriter, r *http.Request) {
	limit := limitParam(r, 100, 1000)
	where, args := contactFilter(r, []any{instID(r)})
	if c := r.URL.Query().Get("cursor"); c != "" {
		args = append(args, decodeIDCursor(c))
		where += fmt.Sprintf(` AND id > $%d`, len(args))
	}
	args = append(args, limit+1)
	rows, err := s.pool.Query(r.Context(), `SELECT `+contactCols+` FROM contacts WHERE `+where+fmt.Sprintf(` ORDER BY id LIMIT $%d`, len(args)), args...)
	if err != nil {
		dbErr(w, err)
		return
	}
	defer rows.Close()
	out := []*contactOut{}
	for rows.Next() {
		if c, err := scanContact(rows); err == nil {
			c.AvatarURL = avatarURL(instID(r), c.JID)
			out = append(out, c)
		}
	}
	var next *string
	if len(out) > limit {
		out = out[:limit]
		next = ptr(encodeIDCursor(out[limit-1].ID))
	}
	var total, withPhone, rel, relPhone int64
	_ = s.pool.QueryRow(r.Context(), `SELECT count(*), count(phone), count(*) FILTER (WHERE rl), count(*) FILTER (WHERE rl AND phone IS NOT NULL)
		FROM (SELECT phone, `+relevantSQL("c")+` AS rl FROM contacts c WHERE c.instance_id=$1) x`, instID(r)).Scan(&total, &withPhone, &rel, &relPhone)
	writeJSON(w, 200, map[string]any{"data": out, "next_cursor": next, "summary": map[string]any{"total": total, "with_phone": withPhone, "only_lid": total - withPhone,
		"interacted": rel, "interacted_with_phone": relPhone, "passing": total - rel}})
}

func (s *Server) listLabels(w http.ResponseWriter, r *http.Request) {
	rows, err := s.pool.Query(r.Context(), `SELECT l.id, l.wa_label_id, l.name, l.color, l.deleted,
		(SELECT count(*) FROM chat_labels cl WHERE cl.instance_id=l.instance_id AND cl.label_id=l.id)
		FROM labels l WHERE l.instance_id=$1 ORDER BY l.deleted, l.name`, instID(r))
	if err != nil {
		dbErr(w, err)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, count int64
		var wa, name string
		var color *int16
		var deleted bool
		if rows.Scan(&id, &wa, &name, &color, &deleted, &count) == nil {
			out = append(out, map[string]any{"id": id, "label_id": wa, "name": name, "color": color, "deleted": deleted, "chats": count})
		}
	}
	writeJSON(w, 200, map[string]any{"data": out, "note": "etiquetas existem apenas em contas WhatsApp Business"})
}

func (s *Server) listGroups(w http.ResponseWriter, r *http.Request) {
	rows, err := s.pool.Query(r.Context(), `SELECT c.id, c.jid, c.name, c.participants, c.last_message_ts,
		(SELECT count(*) FROM group_participants gp WHERE gp.chat_id=c.id AND gp.phone IS NOT NULL)
		FROM chats c WHERE c.instance_id=$1 AND c.kind=2 ORDER BY c.last_message_ts DESC NULLS LAST`, instID(r))
	if err != nil {
		dbErr(w, err)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, withPhone int64
		var jid string
		var name *string
		var parts *int
		var last *time.Time
		if rows.Scan(&id, &jid, &name, &parts, &last, &withPhone) == nil {
			out = append(out, map[string]any{"chat_id": id, "jid": jid, "name": name, "participants": parts, "participants_with_phone": withPhone, "last_message_at": last})
		}
	}
	writeJSON(w, 200, map[string]any{"data": out})
}

// ---------- exportação (streaming, em blocos por keyset) ----------

func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	inst := instID(r)
	kind := chi.URLParam(r, "kind")
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "csv"
	}
	if format != "csv" && format != "ndjson" {
		writeErr(w, 422, "validation", "format deve ser csv ou ndjson")
		return
	}
	var headers []string
	var query string
	cutoff := time.Now().AddDate(0, 0, -daysParam(r))
	switch kind {
	case "contacts":
		headers = []string{"id", "jid", "lid", "phone", "phone_masked", "saved_name", "push_name", "business_name", "in_address_book"}
		query = `SELECT id, jid, COALESCE(lid,''), COALESCE(phone,''), COALESCE(phone_masked,''), COALESCE(saved_name,''), COALESCE(push_name,''),
			COALESCE(business_name,''), in_address_book::text FROM contacts WHERE instance_id=$1 AND id > $2` + exportOrigin(r) + ` ORDER BY id LIMIT 2000`
	case "chats":
		headers = []string{"id", "jid", "lid", "phone", "kind", "name", "last_message_at", "unread_count", "labels"}
		query = `SELECT c.id, c.jid, COALESCE(c.lid,''), COALESCE(c.phone,''), c.kind::text, COALESCE(c.name,''), COALESCE(to_char(c.last_message_ts,'YYYY-MM-DD"T"HH24:MI:SSOF'),''),
			c.unread_count::text, COALESCE((SELECT string_agg(l.name, '|') FROM chat_labels cl JOIN labels l ON l.id=cl.label_id WHERE cl.instance_id=c.instance_id AND cl.chat_id=c.id),'')
			FROM chats c WHERE c.instance_id=$1 AND c.id > $2 AND c.last_message_ts >= $3 ORDER BY c.id LIMIT 2000`
	case "labels":
		headers = []string{"id", "label_id", "name", "chat_jid", "chat_name", "chat_phone"}
		query = `SELECT l.id, l.wa_label_id, l.name, COALESCE(c.jid,''), COALESCE(c.name,''), COALESCE(c.phone,'')
			FROM labels l LEFT JOIN chat_labels cl ON cl.label_id=l.id LEFT JOIN chats c ON c.id=cl.chat_id
			WHERE l.id IN (SELECT id FROM labels WHERE instance_id=$1 AND id > $2 AND NOT deleted ORDER BY id LIMIT 50) ORDER BY l.id`
	case "groups":
		headers = []string{"chat_id", "group_jid", "group_name", "participant_jid", "lid", "phone", "phone_masked", "role"}
		query = `SELECT c.id, c.jid, COALESCE(c.name,''), gp.jid, COALESCE(gp.lid,''), COALESCE(gp.phone,''), COALESCE(gp.phone_masked,''), gp.role::text
			FROM chats c JOIN group_participants gp ON gp.chat_id=c.id
			WHERE c.id IN (SELECT id FROM chats WHERE instance_id=$1 AND id > $2 AND kind=2 ORDER BY id LIMIT 20) ORDER BY c.id`
	case "messages":
		headers = []string{"id", "timestamp", "chat_jid", "chat_name", "from_me", "sender_jid", "sender_phone", "type", "body", "message_id"}
	default:
		writeErr(w, 404, "not_found", "export disponível para: contacts, chats, messages, labels, groups")
		return
	}
	filename := fmt.Sprintf("inst%d-%s-%s.%s", inst, kind, time.Now().Format("20060102-1504"), map[string]string{"csv": "csv", "ndjson": "ndjson"}[format])
	if format == "csv" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	} else {
		w.Header().Set("Content-Type", "application/x-ndjson")
	}
	w.Header().Set("Content-Disposition", "attachment; filename="+filename)
	var cw *csv.Writer
	if format == "csv" {
		_, _ = w.Write([]byte("\xEF\xBB\xBF")) // BOM para o Excel abrir acentos corretamente
		cw = csv.NewWriter(w)
		_ = cw.Write(headers)
	}
	enc := json.NewEncoder(w)
	emit := func(vals []string) {
		if cw != nil {
			_ = cw.Write(vals)
			return
		}
		obj := make(map[string]string, len(headers))
		for i, h := range headers {
			obj[h] = vals[i]
		}
		_ = enc.Encode(obj)
	}
	flush := func() {
		if cw != nil {
			cw.Flush()
		}
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}

	if kind == "messages" {
		var lastTS = cutoff
		var lastID int64
		for {
			rows, err := s.pool.Query(r.Context(), `SELECT m.id, m.ts, c.jid, COALESCE(c.name,''), m.from_me, COALESCE(m.sender_jid,''), COALESCE(m.sender_phone,''),
				m.type, COALESCE(m.body,''), m.wa_id FROM messages m JOIN chats c ON c.id=m.chat_id
				WHERE m.instance_id=$1 AND (m.ts, m.id) > ($2, $3) ORDER BY m.ts, m.id LIMIT 2000`, inst, lastTS, lastID)
			if err != nil {
				return
			}
			n := 0
			for rows.Next() {
				var id int64
				var ts time.Time
				var chat, name, sender, phone, typ, body, wa string
				var fromMe bool
				if rows.Scan(&id, &ts, &chat, &name, &fromMe, &sender, &phone, &typ, &body, &wa) == nil {
					emit([]string{strconv.FormatInt(id, 10), ts.Format(time.RFC3339), chat, name, strconv.FormatBool(fromMe), sender, phone, typ, body, wa})
					lastTS, lastID = ts, id
					n++
				}
			}
			rows.Close()
			flush()
			if n < 2000 || r.Context().Err() != nil {
				return
			}
		}
	}

	var lastID int64
	for {
		args := []any{inst, lastID}
		if kind == "chats" {
			args = append(args, cutoff)
		}
		rows, err := s.pool.Query(r.Context(), query, args...)
		if err != nil {
			return
		}
		n := 0
		startID := lastID
		for rows.Next() {
			ptrs := make([]any, len(headers))
			var id int64
			ptrs[0] = &id
			strs := make([]string, len(headers))
			for i := 1; i < len(headers); i++ {
				ptrs[i] = &strs[i]
			}
			if rows.Scan(ptrs...) == nil {
				strs[0] = strconv.FormatInt(id, 10)
				emit(strs)
				lastID = id
				n++
			}
		}
		rows.Close()
		flush()
		// contatos/chats: página de 2000 linhas; labels/grupos: página por id-pai
		paged := kind == "contacts" || kind == "chats"
		if (paged && n < 2000) || (!paged && lastID == startID) || r.Context().Err() != nil {
			return
		}
	}
}

func exportOrigin(r *http.Request) string {
	switch r.URL.Query().Get("origin") {
	case "interacted":
		return ` AND ` + relevantSQL("contacts")
	case "passing":
		return ` AND NOT ` + relevantSQL("contacts")
	}
	return ""
}
