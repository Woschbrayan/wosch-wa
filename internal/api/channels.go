package api

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---------- Status (stories) ----------

type statusAuthor struct {
	JID       string        `json:"jid"`
	Name      *string       `json:"name"`
	Phone     *string       `json:"phone"`
	AvatarURL string        `json:"avatar_url"`
	FromMe    bool          `json:"from_me"`
	Count     int           `json:"count"`
	LastAt    time.Time     `json:"last_at"`
	Items     []*messageOut `json:"items"`
}

// listStatus devolve os status (stories) agrupados por pessoa, do mais recente para o mais antigo.
// O WhatsApp mantém status por 24h; aqui fica o que foi gravado no período pedido.
func (s *Server) listStatus(w http.ResponseWriter, r *http.Request) {
	inst := instID(r)
	hours, err := strconv.Atoi(r.URL.Query().Get("hours"))
	if err != nil || hours <= 0 {
		hours = 24
	}
	hours = min(hours, 24*30)
	rows, err := s.pool.Query(r.Context(), `SELECT `+msgCols+` FROM messages m
		JOIN chat_aliases a ON a.chat_id=m.chat_id AND a.instance_id=m.instance_id AND a.jid='status@broadcast'
		WHERE m.instance_id=$1 AND m.ts >= $2 ORDER BY m.ts DESC LIMIT 2000`, inst, time.Now().Add(-time.Duration(hours)*time.Hour))
	if err != nil {
		dbErr(w, err)
		return
	}
	var msgs []*messageOut
	for rows.Next() {
		if m, err := scanMessage(rows, false); err == nil {
			msgs = append(msgs, m)
		}
	}
	rows.Close()
	s.enrichMessages(r.Context(), inst, msgs)

	groups := map[string]*statusAuthor{}
	var order []string
	for _, m := range msgs {
		key := "me"
		if !m.FromMe && m.SenderJID != nil {
			key = *m.SenderJID
		}
		g, ok := groups[key]
		if !ok {
			g = &statusAuthor{JID: key, FromMe: m.FromMe, Name: m.SenderName, Phone: m.SenderPhone, LastAt: m.TS}
			if m.FromMe {
				g.Name = ptr("Meu status")
			} else {
				g.AvatarURL = avatarURL(inst, key)
			}
			groups[key] = g
			order = append(order, key)
		}
		g.Count++
		g.Items = append(g.Items, m)
	}
	out := make([]*statusAuthor, 0, len(order))
	for _, k := range order {
		g := groups[k]
		sort.Slice(g.Items, func(i, j int) bool { return g.Items[i].TS.Before(g.Items[j].TS) })
		out = append(out, g)
	}
	writeJSON(w, 200, map[string]any{"data": out, "hours": hours, "total": len(msgs)})
}

// ---------- Canais (newsletters) ----------

func (s *Server) listChannels(w http.ResponseWriter, r *http.Request) {
	inst := instID(r)
	rows, err := s.pool.Query(r.Context(), `SELECT c.id, c.jid, c.name, c.last_message_ts, c.last_preview, c.unread_count, c.muted_until,
		(SELECT count(*) FROM messages m WHERE m.instance_id=c.instance_id AND m.chat_id=c.id)
		FROM chats c WHERE c.instance_id=$1 AND c.kind=3 ORDER BY c.last_message_ts DESC NULLS LAST, c.id DESC`, inst)
	if err != nil {
		dbErr(w, err)
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	var jids []string
	for rows.Next() {
		var id, posts int64
		var jid string
		var name, preview *string
		var last, muted *time.Time
		var unread int
		if rows.Scan(&id, &jid, &name, &last, &preview, &unread, &muted, &posts) == nil {
			out = append(out, map[string]any{"id": id, "jid": jid, "name": name, "last_post_at": last, "last_post_preview": preview,
				"unread_count": unread, "muted": muted != nil && muted.After(time.Now()), "posts": posts, "avatar_url": avatarURL(inst, jid)})
			jids = append(jids, jid)
		}
	}
	s.prefetchAvatars(inst, jids)
	writeJSON(w, 200, map[string]any{"data": out})
}

// syncChannel busca os posts recentes do canal no WhatsApp (o histórico não traz posts de canais).
func (s *Server) syncChannel(w http.ResponseWriter, r *http.Request) {
	jid := pathParam(r, "jid")
	if !strings.Contains(jid, "@") {
		jid += "@newsletter"
	}
	var body struct {
		Count int `json:"count"`
	}
	_ = decode(r, &body)
	rep, err := s.bus.Command(r.Context(), instID(r), "newsletter.messages", map[string]any{"jid": jid, "count": body.Count}, 40*time.Second)
	s.replyCmd(w, rep, err)
}
