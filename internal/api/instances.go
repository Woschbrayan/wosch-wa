package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/wosch/wosch-wa/internal/auth"
	"github.com/wosch/wosch-wa/internal/bus"
	"github.com/wosch/wosch-wa/internal/domain"
	"github.com/wosch/wosch-wa/internal/logs"
)

type instanceOut struct {
	ID            int                     `json:"id"`
	Name          string                  `json:"name"`
	Phone         *string                 `json:"phone"`
	JID           *string                 `json:"jid"`
	LID           *string                 `json:"lid"`
	PushName      *string                 `json:"push_name"`
	BusinessName  *string                 `json:"business_name"`
	Platform      *string                 `json:"platform"`
	Status        string                  `json:"status"`
	StatusReason  *string                 `json:"status_reason"`
	HistoryDays   int                     `json:"history_days"`
	ProxyURL      *string                 `json:"proxy_url"`
	Settings      domain.InstanceSettings `json:"settings"`
	Worker        *string                 `json:"worker"`
	Online        bool                    `json:"engine_online"`
	CreatedBy     *string                 `json:"created_by_name"`
	ConnectedAt   *time.Time              `json:"connected_at"`
	LastSeenAt    *time.Time              `json:"last_seen_at"`
	CreatedAt     time.Time               `json:"created_at"`
	Chats         int64                   `json:"chats"`
	Contacts      int64                   `json:"contacts"`
	PhonesKnown   int64                   `json:"contacts_with_phone"`
	Relevant      int64                   `json:"contacts_interacted"`
	RelevantPhone int64                   `json:"contacts_interacted_with_phone"`
	SentToday     int64                   `json:"sent_today"`
	MsgsToday     int64                   `json:"messages_today"`
	Groups        int64                   `json:"groups"`
	Channels      int64                   `json:"channels"`
	AvatarURL     string                  `json:"avatar_url"`
}

var instanceSelect = `SELECT i.id, i.name, i.phone, i.wa_jid, i.wa_lid, i.push_name, i.business_name, i.platform, i.status, i.status_reason,
	i.history_days, i.proxy_url, i.settings, i.worker_id, (i.lease_until > now()), u.name, i.connected_at, i.last_seen_at, i.created_at,
	(SELECT count(*) FROM chats c WHERE c.instance_id=i.id AND c.kind IN (1,2)),
	(SELECT count(*) FROM contacts c WHERE c.instance_id=i.id),
	(SELECT count(*) FROM contacts c WHERE c.instance_id=i.id AND c.phone IS NOT NULL),
	(SELECT count(*) FROM contacts c WHERE c.instance_id=i.id AND ` + relevantSQL("c") + `),
	(SELECT count(*) FROM contacts c WHERE c.instance_id=i.id AND c.phone IS NOT NULL AND ` + relevantSQL("c") + `),
	(SELECT count(*) FROM send_jobs j WHERE j.instance_id=i.id AND j.status='sent' AND j.created_at >= date_trunc('day', now())),
	(SELECT count(*) FROM messages m WHERE m.instance_id=i.id AND m.ts >= date_trunc('day', now())),
	(SELECT count(*) FROM chats c WHERE c.instance_id=i.id AND c.kind=2),
	(SELECT count(*) FROM chats c WHERE c.instance_id=i.id AND c.kind=3)
	FROM instances i LEFT JOIN users u ON u.id=i.created_by`

func scanInstance(row interface{ Scan(...any) error }) (*instanceOut, error) {
	var o instanceOut
	var raw []byte
	var online *bool
	err := row.Scan(&o.ID, &o.Name, &o.Phone, &o.JID, &o.LID, &o.PushName, &o.BusinessName, &o.Platform, &o.Status, &o.StatusReason,
		&o.HistoryDays, &o.ProxyURL, &raw, &o.Worker, &online, &o.CreatedBy, &o.ConnectedAt, &o.LastSeenAt, &o.CreatedAt,
		&o.Chats, &o.Contacts, &o.PhonesKnown, &o.Relevant, &o.RelevantPhone, &o.SentToday, &o.MsgsToday, &o.Groups, &o.Channels)
	if err != nil {
		return nil, err
	}
	o.Settings = domain.DefaultSettings()
	_ = json.Unmarshal(raw, &o.Settings)
	if o.Settings.WebhookSecret != "" {
		o.Settings.WebhookSecret = o.Settings.WebhookSecret[:4] + "••••••••"
	}
	o.Online = online != nil && *online
	if o.JID != nil {
		o.AvatarURL = avatarURL(o.ID, *o.JID)
	}
	return &o, nil
}

func (s *Server) listInstances(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	q := instanceSelect
	args := []any{}
	if p.Instances != nil {
		ids := make([]int32, len(p.Instances))
		for i, v := range p.Instances {
			ids[i] = int32(v)
		}
		q += ` WHERE i.id=ANY($1)`
		args = append(args, ids)
	}
	if st := r.URL.Query().Get("status"); st != "" {
		if len(args) == 0 {
			q += ` WHERE i.status=$1`
		} else {
			q += ` AND i.status=$2`
		}
		args = append(args, st)
	}
	rows, err := s.pool.Query(r.Context(), q+` ORDER BY i.id`, args...)
	if err != nil {
		dbErr(w, err)
		return
	}
	defer rows.Close()
	out := []*instanceOut{}
	for rows.Next() {
		if o, err := scanInstance(rows); err == nil {
			out = append(out, o)
		} else {
			slog.Error("scan instance", "err", err)
		}
	}
	writeJSON(w, 200, map[string]any{"data": out})
}

func (s *Server) getInstance(w http.ResponseWriter, r *http.Request) {
	o, err := scanInstance(s.pool.QueryRow(r.Context(), instanceSelect+` WHERE i.id=$1`, instID(r)))
	if err != nil {
		dbErr(w, err)
		return
	}
	writeJSON(w, 200, o)
}

type instanceInput struct {
	Name        *string         `json:"name"`
	HistoryDays *int            `json:"history_days"`
	ProxyURL    *string         `json:"proxy_url"`
	Settings    json.RawMessage `json:"settings"`
}

func validateSettings(st *domain.InstanceSettings) error {
	for _, e := range st.WebhookEvents {
		if !slices.Contains(domain.AllEvents, e) {
			return errors.New("evento de webhook inválido: " + e)
		}
	}
	if st.WebhookURL != "" && !strings.HasPrefix(st.WebhookURL, "http://") && !strings.HasPrefix(st.WebhookURL, "https://") {
		return errors.New("webhook_url precisa começar com http:// ou https://")
	}
	if st.RatePerMinute < 1 || st.RatePerMinute > 120 {
		return errors.New("rate_per_minute deve ficar entre 1 e 120")
	}
	if st.JitterMinMs < 0 || st.JitterMaxMs < st.JitterMinMs || st.JitterMaxMs > 60000 {
		return errors.New("jitter inválido: 0 ≤ jitter_min_ms ≤ jitter_max_ms ≤ 60000")
	}
	if st.DailyLimit < 0 {
		return errors.New("daily_limit não pode ser negativo")
	}
	return nil
}

func (s *Server) createInstance(w http.ResponseWriter, r *http.Request) {
	var in instanceInput
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "invalid_body", err.Error())
		return
	}
	if in.Name == nil || strings.TrimSpace(*in.Name) == "" {
		writeErr(w, 422, "validation", "name é obrigatório")
		return
	}
	days := 180
	if in.HistoryDays != nil {
		days = *in.HistoryDays
	}
	if days < 1 || days > 365 {
		writeErr(w, 422, "validation", "history_days deve ficar entre 1 e 365")
		return
	}
	st := domain.DefaultSettings()
	st.WebhookSecret = auth.NewSecret()
	if len(in.Settings) > 0 {
		if err := json.Unmarshal(in.Settings, &st); err != nil {
			writeErr(w, 422, "validation", "settings inválido: "+err.Error())
			return
		}
	}
	if err := validateSettings(&st); err != nil {
		writeErr(w, 422, "validation", err.Error())
		return
	}
	raw, _ := json.Marshal(st)
	p := principal(r)
	var id int
	if err := s.pool.QueryRow(r.Context(), `INSERT INTO instances (name, history_days, settings, proxy_url, created_by) VALUES ($1,$2,$3,NULLIF($4,''),$5) RETURNING id`,
		strings.TrimSpace(*in.Name), days, raw, deref(in.ProxyURL), p.UserID).Scan(&id); err != nil {
		dbErr(w, err)
		return
	}
	logs.Audit(r.Context(), s.pool, p.UserID, p.KeyID, "instance.create", "instance:"+strconv.Itoa(id), map[string]any{"name": *in.Name}, clientIP(r))
	o, _ := scanInstance(s.pool.QueryRow(r.Context(), instanceSelect+` WHERE i.id=$1`, id))
	o.Settings.WebhookSecret = st.WebhookSecret // exibido completo só na criação
	writeJSON(w, 201, o)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (s *Server) updateInstance(w http.ResponseWriter, r *http.Request) {
	id := instID(r)
	var in instanceInput
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "invalid_body", err.Error())
		return
	}
	var raw []byte
	var oldDays int
	var oldProxy *string
	if err := s.pool.QueryRow(r.Context(), `SELECT settings, history_days, proxy_url FROM instances WHERE id=$1`, id).Scan(&raw, &oldDays, &oldProxy); err != nil {
		dbErr(w, err)
		return
	}
	st := domain.DefaultSettings()
	_ = json.Unmarshal(raw, &st)
	oldSecret := st.WebhookSecret
	if len(in.Settings) > 0 {
		// merge parcial: só os campos enviados mudam
		if err := json.Unmarshal(in.Settings, &st); err != nil {
			writeErr(w, 422, "validation", "settings inválido: "+err.Error())
			return
		}
		if strings.Contains(st.WebhookSecret, "••") {
			st.WebhookSecret = oldSecret
		}
	}
	if err := validateSettings(&st); err != nil {
		writeErr(w, 422, "validation", err.Error())
		return
	}
	if in.HistoryDays != nil && (*in.HistoryDays < 1 || *in.HistoryDays > 365) {
		writeErr(w, 422, "validation", "history_days deve ficar entre 1 e 365")
		return
	}
	newRaw, _ := json.Marshal(st)
	_, err := s.pool.Exec(r.Context(), `UPDATE instances SET name=COALESCE(NULLIF($2,''),name), history_days=COALESCE($3,history_days),
		proxy_url=CASE WHEN $4::text IS NULL THEN proxy_url ELSE NULLIF($4,'') END, settings=$5 WHERE id=$1`,
		id, deref(in.Name), in.HistoryDays, in.ProxyURL, newRaw)
	if err != nil {
		dbErr(w, err)
		return
	}
	s.hooks.Invalidate(id)
	reloaded := false
	if rep, err := s.bus.Command(r.Context(), id, "settings.reload", nil, 5*time.Second); err == nil && rep.OK {
		reloaded = true
	}
	p := principal(r)
	logs.Audit(r.Context(), s.pool, p.UserID, p.KeyID, "instance.update", "instance:"+strconv.Itoa(id), json.RawMessage(redactSettings(in)), clientIP(r))
	o, _ := scanInstance(s.pool.QueryRow(r.Context(), instanceSelect+` WHERE i.id=$1`, id))
	proxyChanged := in.ProxyURL != nil && deref(in.ProxyURL) != deref(oldProxy)
	writeJSON(w, 200, map[string]any{"instance": o, "applied_live": reloaded, "restart_required": proxyChanged})
}

func redactSettings(in instanceInput) []byte {
	var m map[string]any
	_ = json.Unmarshal(in.Settings, &m)
	if _, ok := m["webhook_secret"]; ok {
		m["webhook_secret"] = "***"
	}
	out, _ := json.Marshal(map[string]any{"name": in.Name, "history_days": in.HistoryDays, "proxy_url": in.ProxyURL, "settings": m})
	return out
}

func (s *Server) deleteInstance(w http.ResponseWriter, r *http.Request) {
	id := instID(r)
	_, _ = s.bus.Command(r.Context(), id, "logout", nil, 10*time.Second)
	if _, err := s.pool.Exec(r.Context(), `UPDATE instances SET desired_on=false, status='deleting' WHERE id=$1`, id); err != nil {
		dbErr(w, err)
		return
	}
	p := principal(r)
	logs.Audit(r.Context(), s.pool, p.UserID, p.KeyID, "instance.delete", "instance:"+strconv.Itoa(id), nil, clientIP(r))
	go s.purgeInstance(id)
	writeJSON(w, 202, map[string]any{"deleting": true})
}

// purgeInstance remove os dados em lotes para não travar o banco.
func (s *Server) purgeInstance(id int) {
	ctx := context.Background()
	for {
		tag, err := s.pool.Exec(ctx, `DELETE FROM messages WHERE (id, ts) IN (SELECT id, ts FROM messages WHERE instance_id=$1 LIMIT 5000)`, id)
		if err != nil || tag.RowsAffected() == 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	for _, q := range []string{`DELETE FROM chat_labels WHERE instance_id=$1`, `DELETE FROM labels WHERE instance_id=$1`,
		`DELETE FROM chats WHERE instance_id=$1`, `DELETE FROM contacts WHERE instance_id=$1`, `DELETE FROM lid_map WHERE instance_id=$1`,
		`DELETE FROM send_jobs WHERE instance_id=$1`, `DELETE FROM instances WHERE id=$1`} {
		if _, err := s.pool.Exec(ctx, q, id); err != nil {
			slog.Error("purge instance", "id", id, "err", err)
		}
	}
	_ = s.bus.JS.DeleteConsumer(ctx, bus.StreamSend, "send-"+strconv.Itoa(id))
}

// connectInstance inicia o pareamento por QR code ou por código no número.
func (s *Server) connectInstance(w http.ResponseWriter, r *http.Request) {
	id := instID(r)
	var req struct {
		Method string `json:"method"`
		Phone  string `json:"phone"`
	}
	_ = decode(r, &req)
	if req.Method == "" {
		req.Method = "qr"
	}
	if req.Method != "qr" && req.Method != "code" {
		writeErr(w, 422, "validation", "method deve ser qr ou code")
		return
	}
	if req.Method == "code" && len(onlyDigits(req.Phone)) < 10 {
		writeErr(w, 422, "validation", "para conectar por código informe phone com DDI e DDD, ex.: 5541999999999")
		return
	}
	var jid *string
	_ = s.pool.QueryRow(r.Context(), `SELECT wa_jid FROM instances WHERE id=$1`, id).Scan(&jid)
	if jid != nil {
		// já pareada: só religa
		_, _ = s.pool.Exec(r.Context(), `UPDATE instances SET desired_on=true WHERE id=$1`, id)
		if rep, err := s.bus.Command(r.Context(), id, "status", nil, 3*time.Second); err == nil && rep.OK {
			writeJSON(w, 200, map[string]any{"status": "already_paired", "detail": json.RawMessage(rep.Data)})
			return
		}
		rep, err := s.bus.Control(r.Context(), "claim", map[string]any{"instance_id": id}, 20*time.Second)
		s.replyCmd(w, rep, err)
		return
	}
	// pareamento em andamento neste ou em outro engine?
	if rep, err := s.bus.Command(r.Context(), id, "pair", nil, 3*time.Second); err == nil && rep.OK {
		s.replyCmd(w, rep, nil)
		return
	} else if err == nil && !rep.OK {
		// sessão antiga em estado estranho: encerra e recomeça
		_, _ = s.bus.Command(r.Context(), id, "disconnect", nil, 5*time.Second)
		time.Sleep(time.Second)
	}
	p := principal(r)
	logs.Audit(r.Context(), s.pool, p.UserID, p.KeyID, "instance.connect", "instance:"+strconv.Itoa(id), map[string]any{"method": req.Method}, clientIP(r))
	rep, err := s.bus.Control(r.Context(), "claim", map[string]any{"instance_id": id, "pair": map[string]any{"method": req.Method, "phone": req.Phone}}, 25*time.Second)
	s.replyCmd(w, rep, err)
}

func onlyDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (s *Server) replyCmd(w http.ResponseWriter, rep *domain.CommandReply, err error) {
	if err != nil {
		if errors.Is(err, bus.ErrNotRunning) {
			writeErr(w, 409, "instance_not_running", "a instância não está ativa: conecte-a primeiro")
			return
		}
		writeErr(w, 504, "engine_timeout", err.Error())
		return
	}
	if !rep.OK {
		code := rep.Code
		if code == 0 {
			code = 400
		}
		writeErr(w, code, "engine_error", rep.Error)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(200)
	_, _ = w.Write(rep.Data)
}

func (s *Server) qrInstance(w http.ResponseWriter, r *http.Request) {
	rep, err := s.bus.Command(r.Context(), instID(r), "qr", nil, 5*time.Second)
	s.replyCmd(w, rep, err)
}

func (s *Server) statusInstance(w http.ResponseWriter, r *http.Request) {
	id := instID(r)
	rep, err := s.bus.Command(r.Context(), id, "status", nil, 4*time.Second)
	if err == nil && rep.OK {
		s.replyCmd(w, rep, nil)
		return
	}
	var status string
	var reason *string
	_ = s.pool.QueryRow(r.Context(), `SELECT status, status_reason FROM instances WHERE id=$1`, id).Scan(&status, &reason)
	writeJSON(w, 200, map[string]any{"status": status, "reason": reason, "logged_in": false, "connected": false, "engine_online": false})
}

func (s *Server) cmdSimple(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := principal(r)
		if action == "logout" || action == "restart" {
			logs.Audit(r.Context(), s.pool, p.UserID, p.KeyID, "instance."+action, "instance:"+strconv.Itoa(instID(r)), nil, clientIP(r))
		}
		rep, err := s.bus.Command(r.Context(), instID(r), action, nil, 30*time.Second)
		if action == "logout" && errors.Is(err, bus.ErrNotRunning) {
			_, _ = s.pool.Exec(r.Context(), `UPDATE instances SET wa_jid=NULL, wa_device=NULL, desired_on=false, status='logged_out' WHERE id=$1`, instID(r))
			writeJSON(w, 200, map[string]any{"status": "logged_out", "note": "sessão local removida; se o aparelho ainda aparecer no celular, remova em Aparelhos conectados"})
			return
		}
		s.replyCmd(w, rep, err)
	}
}

func (s *Server) disconnectInstance(w http.ResponseWriter, r *http.Request) {
	id := instID(r)
	_, _ = s.pool.Exec(r.Context(), `UPDATE instances SET desired_on=false WHERE id=$1`, id)
	rep, err := s.bus.Command(r.Context(), id, "disconnect", nil, 10*time.Second)
	if errors.Is(err, bus.ErrNotRunning) {
		writeJSON(w, 200, map[string]any{"status": "disconnected"})
		return
	}
	s.replyCmd(w, rep, err)
}

// cmdProxy repassa o corpo JSON como comando para o engine dono da instância.
func (s *Server) cmdProxy(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body json.RawMessage
		if r.Body != nil && r.ContentLength != 0 {
			if err := decode(r, &body); err != nil {
				writeErr(w, 400, "invalid_body", err.Error())
				return
			}
		}
		rep, err := s.bus.Command(r.Context(), instID(r), action, body, 60*time.Second)
		s.replyCmd(w, rep, err)
	}
}

func (s *Server) groupCmd(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body := map[string]any{}
		if r.Method != http.MethodGet && r.ContentLength != 0 {
			if err := decode(r, &body); err != nil {
				writeErr(w, 400, "invalid_body", err.Error())
				return
			}
		}
		jid := pathParam(r, "jid")
		if !strings.Contains(jid, "@") {
			jid += "@g.us"
		}
		body["jid"] = jid
		if r.URL.Query().Get("reset") == "true" {
			body["reset"] = true
		}
		rep, err := s.bus.Command(r.Context(), instID(r), action, body, 60*time.Second)
		s.replyCmd(w, rep, err)
	}
}

func (s *Server) profilePhoto(w http.ResponseWriter, r *http.Request) {
	rep, err := s.bus.Command(r.Context(), instID(r), "profile_picture", map[string]any{"jid": pathParam(r, "jid")}, 20*time.Second)
	s.replyCmd(w, rep, err)
}

func (s *Server) testWebhook(w http.ResponseWriter, r *http.Request) {
	id := instID(r)
	var raw []byte
	if err := s.pool.QueryRow(r.Context(), `SELECT settings FROM instances WHERE id=$1`, id).Scan(&raw); err != nil {
		dbErr(w, err)
		return
	}
	st := domain.DefaultSettings()
	_ = json.Unmarshal(raw, &st)
	if st.WebhookURL == "" {
		writeErr(w, 422, "validation", "configure webhook_url antes de testar")
		return
	}
	data, _ := json.Marshal(map[string]any{"test": true, "message": "Teste de webhook do Wosch WA"})
	body, _ := json.Marshal(domain.Envelope{Instance: id, Type: "webhook.test", TS: time.Now().UTC(), Data: data})
	code, latency, err := s.hooks.Post(r.Context(), st.WebhookURL, st.WebhookSecret, "webhook.test", body)
	entry := logs.WebhookLog{TS: time.Now(), Instance: id, Event: "webhook.test", URL: st.WebhookURL, Status: code, Attempt: 1, LatencyMs: latency}
	out := map[string]any{"url": st.WebhookURL, "status_code": code, "latency_ms": latency, "ok": err == nil && code < 300}
	if err != nil {
		entry.Error = err.Error()
		out["error"] = err.Error()
	}
	s.logs.Webhook(entry)
	writeJSON(w, 200, out)
}
