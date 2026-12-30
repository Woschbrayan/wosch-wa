package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const avatarTTL = 12 * time.Hour

// avatarURL é o endereço da foto exposto na API (o servidor resolve e redireciona).
func avatarURL(inst int, jid string) string {
	if jid == "" {
		return ""
	}
	return "/api/v1/instances/" + strconv.Itoa(inst) + "/avatar/" + url.PathEscape(jid)
}

// avatar devolve a foto de perfil (contato, grupo ou chat) via redirect para a CDN do WhatsApp.
// Cache em banco por 12h (inclusive "sem foto"). Nunca segura a conexão por mais de ~3s:
// se o WhatsApp demorar, responde 404 sem cache e a busca continua em segundo plano.
func (s *Server) avatar(w http.ResponseWriter, r *http.Request) {
	inst := instID(r)
	jid := pathParam(r, "jid")
	if !strings.Contains(jid, "@") {
		jid = onlyDigits(jid) + "@s.whatsapp.net"
	}
	full := r.URL.Query().Get("full") == "true"
	if u, fresh, ok := s.cachedAvatar(r.Context(), inst, jid, full); ok && fresh {
		s.serveAvatar(w, r, u)
		return
	}
	done := s.fetchAvatar(inst, jid, full)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
	case <-r.Context().Done():
		return
	}
	if u, _, ok := s.cachedAvatar(r.Context(), inst, jid, full); ok {
		s.serveAvatar(w, r, u)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Retry-After", "3")
	http.Error(w, "foto ainda carregando", http.StatusNotFound)
}

func avatarKey(jid string, full bool) string {
	if full {
		return jid + "#full"
	}
	return jid
}

func (s *Server) cachedAvatar(ctx context.Context, inst int, jid string, full bool) (*string, bool, bool) {
	var u *string
	var checked time.Time
	err := s.pool.QueryRow(ctx, `SELECT url, checked_at FROM avatars WHERE instance_id=$1 AND jid=$2`, inst, avatarKey(jid, full)).Scan(&u, &checked)
	if err != nil {
		return nil, false, false
	}
	return u, time.Since(checked) < avatarTTL, true
}

// fetchAvatar busca a foto no engine uma única vez por JID (deduplicado) e grava no cache.
func (s *Server) fetchAvatar(inst int, jid string, full bool) <-chan struct{} {
	key := strconv.Itoa(inst) + "|" + avatarKey(jid, full)
	s.avMu.Lock()
	if ch, ok := s.avInflight[key]; ok {
		s.avMu.Unlock()
		return ch
	}
	ch := make(chan struct{})
	s.avInflight[key] = ch
	s.avMu.Unlock()
	go func() {
		defer func() {
			s.avMu.Lock()
			delete(s.avInflight, key)
			s.avMu.Unlock()
			close(ch)
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		rep, err := s.bus.Command(ctx, inst, "profile_picture", map[string]any{"jid": jid, "preview": !full}, 25*time.Second)
		if err != nil || !rep.OK {
			return // engine fora ou limite: não grava negativo, tenta de novo depois
		}
		var out struct {
			URL    *string `json:"url"`
			ID     string  `json:"id"`
			Name   string  `json:"name"`
			Reason string  `json:"reason"`
		}
		_ = json.Unmarshal(rep.Data, &out)
		if out.URL == nil && out.Reason != "" && strings.HasSuffix(jid, "@newsletter") {
			s.logs.Event(inst, "warn", "avatar", "canal sem metadados: "+out.Reason, map[string]any{"jid": jid})
		}
		if out.Name != "" { // canais: aproveita os metadados para preencher o nome
			_, _ = s.pool.Exec(ctx, `UPDATE chats SET name=$3 WHERE instance_id=$1 AND jid=$2 AND (name IS NULL OR name='')`, inst, jid, out.Name)
		}
		_, _ = s.pool.Exec(ctx, `INSERT INTO avatars (instance_id, jid, url, picture_id, checked_at) VALUES ($1,$2,$3,NULLIF($4,''),now())
			ON CONFLICT (instance_id, jid) DO UPDATE SET url=EXCLUDED.url, picture_id=EXCLUDED.picture_id, checked_at=now()`,
			inst, avatarKey(jid, full), out.URL, out.ID)
	}()
	return ch
}

// prefetchAvatars aquece o cache das fotos de uma página de conversas/contatos.
func (s *Server) prefetchAvatars(inst int, jids []string) {
	if len(jids) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		rows, err := s.pool.Query(ctx, `SELECT jid FROM avatars WHERE instance_id=$1 AND jid=ANY($2) AND checked_at > now() - interval '12 hours'`, inst, jids)
		if err != nil {
			return
		}
		have := map[string]bool{}
		for rows.Next() {
			var j string
			if rows.Scan(&j) == nil {
				have[j] = true
			}
		}
		rows.Close()
		for _, j := range jids {
			if !have[j] {
				s.fetchAvatar(inst, j, false)
			}
		}
	}()
}

func (s *Server) serveAvatar(w http.ResponseWriter, r *http.Request, u *string) {
	if u == nil || *u == "" {
		w.Header().Set("Cache-Control", "private, max-age=3600")
		http.Error(w, "sem foto de perfil", http.StatusNotFound)
		return
	}
	if r.URL.Query().Get("format") == "json" {
		writeJSON(w, 200, map[string]any{"url": *u})
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=1800")
	http.Redirect(w, r, *u, http.StatusFound)
}

// ---------- menções e nomes ----------

type person struct {
	JID   string  `json:"jid"`
	Phone *string `json:"phone"`
	Name  *string `json:"name"`
}

// resolvePeople devolve nome e número para uma lista de JIDs (@lid ou @s.whatsapp.net),
// incluindo o próprio número da instância.
func (s *Server) resolvePeople(ctx context.Context, inst int, jids []string) map[string]person {
	out := map[string]person{}
	if len(jids) == 0 {
		return out
	}
	rows, err := s.pool.Query(ctx, `SELECT jid, lid, phone, COALESCE(saved_name, push_name, business_name) FROM contacts
		WHERE instance_id=$1 AND (jid=ANY($2) OR lid=ANY($2))`, inst, jids)
	if err == nil {
		for rows.Next() {
			var jid string
			var lid, phone, name *string
			if rows.Scan(&jid, &lid, &phone, &name) == nil {
				p := person{JID: jid, Phone: phone, Name: name}
				out[jid] = p
				if lid != nil {
					out[*lid] = p
				}
			}
		}
		rows.Close()
	}
	// LIDs ainda sem contato: tenta o mapa LID -> número
	var missing []string
	for _, j := range jids {
		if _, ok := out[j]; !ok {
			missing = append(missing, j)
		}
	}
	if len(missing) > 0 {
		rows, err := s.pool.Query(ctx, `SELECT lid, pn FROM lid_map WHERE instance_id=$1 AND lid=ANY($2)`, inst, missing)
		if err == nil {
			for rows.Next() {
				var lid, pn string
				if rows.Scan(&lid, &pn) == nil {
					ph := strings.SplitN(pn, "@", 2)[0]
					out[lid] = person{JID: pn, Phone: &ph}
				}
			}
			rows.Close()
		}
	}
	// o próprio número da instância
	var waJID, waLID, phone, push *string
	if s.pool.QueryRow(ctx, `SELECT wa_jid, wa_lid, phone, push_name FROM instances WHERE id=$1`, inst).Scan(&waJID, &waLID, &phone, &push) == nil {
		name := "Você"
		if push != nil && *push != "" {
			name = *push + " (você)"
		}
		me := person{Phone: phone, Name: &name}
		if waJID != nil {
			me.JID = *waJID
			out[*waJID] = me
		}
		if waLID != nil {
			out[*waLID] = me
		}
	}
	return out
}

var mentionRe = regexp.MustCompile(`@(\d{5,})`)

// renderMentions troca "@<número ou lid>" por "@Nome" usando as menções da mensagem.
func renderMentions(body string, mentions []string, people map[string]person) (string, []person) {
	if len(mentions) == 0 {
		return body, nil
	}
	byUser := map[string]person{}
	list := make([]person, 0, len(mentions))
	for _, m := range mentions {
		p, ok := people[m]
		if !ok {
			p = person{JID: m}
		}
		user := strings.SplitN(m, "@", 2)[0]
		byUser[user] = p
		list = append(list, p)
	}
	rendered := mentionRe.ReplaceAllStringFunc(body, func(tok string) string {
		p, ok := byUser[tok[1:]]
		if !ok {
			return tok
		}
		if p.Name != nil && *p.Name != "" {
			return "@" + *p.Name
		}
		if p.Phone != nil {
			return "@" + *p.Phone
		}
		return tok
	})
	return rendered, list
}
