package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// filtro comum: instance_id, cursor (created_at|id), limite
func logFilter(r *http.Request, args []any, where string) (string, []any) {
	q := r.URL.Query()
	p := principal(r)
	if v, err := strconv.Atoi(q.Get("instance_id")); err == nil {
		args = append(args, v)
		where += fmt.Sprintf(` AND instance_id=$%d`, len(args))
	} else if p.Instances != nil {
		ids := make([]int32, len(p.Instances))
		for i, v := range p.Instances {
			ids[i] = int32(v)
		}
		args = append(args, ids)
		where += fmt.Sprintf(` AND instance_id=ANY($%d)`, len(args))
	}
	if v := q.Get("from"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			args = append(args, t)
			where += fmt.Sprintf(` AND created_at >= $%d`, len(args))
		}
	}
	if ts, id, ok := decodeCursor(q.Get("cursor")); ok {
		args = append(args, ts, id)
		where += fmt.Sprintf(` AND (created_at, id) < ($%d, $%d)`, len(args)-1, len(args))
	}
	return where, args
}

func (s *Server) apiLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := limitParam(r, 50, 500)
	where, args := logFilter(r, []any{}, `created_at > now() - interval '90 days'`)
	if v, err := strconv.ParseInt(q.Get("api_key_id"), 10, 64); err == nil {
		args = append(args, v)
		where += fmt.Sprintf(` AND api_key_id=$%d`, len(args))
	}
	switch q.Get("status") {
	case "2xx":
		where += ` AND status BETWEEN 200 AND 299`
	case "4xx":
		where += ` AND status BETWEEN 400 AND 499`
	case "5xx":
		where += ` AND status >= 500`
	case "error":
		where += ` AND status >= 400`
	}
	if m := q.Get("method"); m != "" {
		args = append(args, m)
		where += fmt.Sprintf(` AND method=$%d`, len(args))
	}
	args = append(args, limit+1)
	rows, err := s.pool.Query(r.Context(), `SELECT l.id, l.created_at, l.method, l.route, l.path, l.status, l.latency_ms, l.api_key_id,
		k.name, k.prefix, l.user_id, u.name, l.instance_id, l.ip, l.request, l.error
		FROM api_logs l LEFT JOIN api_keys k ON k.id=l.api_key_id LEFT JOIN users u ON u.id=l.user_id
		WHERE `+prefixCols(where, "l.")+fmt.Sprintf(` ORDER BY l.created_at DESC, l.id DESC LIMIT $%d`, len(args)), args...)
	if err != nil {
		dbErr(w, err)
		return
	}
	defer rows.Close()
	type row struct {
		ID        int64     `json:"id"`
		At        time.Time `json:"created_at"`
		Method    string    `json:"method"`
		Route     string    `json:"route"`
		Path      string    `json:"path"`
		Status    int       `json:"status"`
		Latency   int       `json:"latency_ms"`
		KeyID     *int64    `json:"api_key_id"`
		KeyName   *string   `json:"api_key_name"`
		KeyPrefix *string   `json:"api_key_prefix"`
		UserID    *int64    `json:"user_id"`
		UserName  *string   `json:"user_name"`
		Instance  *int      `json:"instance_id"`
		IP        *string   `json:"ip"`
		Request   *string   `json:"request"`
		Error     *string   `json:"error"`
	}
	out := []row{}
	for rows.Next() {
		var x row
		if rows.Scan(&x.ID, &x.At, &x.Method, &x.Route, &x.Path, &x.Status, &x.Latency, &x.KeyID, &x.KeyName, &x.KeyPrefix,
			&x.UserID, &x.UserName, &x.Instance, &x.IP, &x.Request, &x.Error) == nil {
			out = append(out, x)
		}
	}
	var next *string
	if len(out) > limit {
		out = out[:limit]
		next = ptr(encodeCursor(out[limit-1].At, out[limit-1].ID))
	}
	writeJSON(w, 200, page{Data: out, NextCursor: next})
}

// prefixCols qualifica as colunas do filtro com o alias da tabela.
func prefixCols(where, alias string) string {
	out := where
	for _, c := range []string{"created_at", "instance_id", "api_key_id", "status", "method", "level", "type", "id"} {
		out = replaceWord(out, c, alias+c)
	}
	return out
}

func replaceWord(s, word, repl string) string {
	res := []byte{}
	for i := 0; i < len(s); {
		if i+len(word) <= len(s) && s[i:i+len(word)] == word &&
			(i == 0 || !isIdent(s[i-1])) && (i+len(word) == len(s) || !isIdent(s[i+len(word)])) {
			res = append(res, repl...)
			i += len(word)
			continue
		}
		res = append(res, s[i])
		i++
	}
	return string(res)
}

func isIdent(b byte) bool {
	return b == '_' || b == '.' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func (s *Server) eventLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := limitParam(r, 50, 500)
	where, args := logFilter(r, []any{}, `created_at > now() - interval '90 days'`)
	if v := q.Get("level"); v != "" {
		args = append(args, v)
		where += fmt.Sprintf(` AND level=$%d`, len(args))
	}
	if v := q.Get("type"); v != "" {
		args = append(args, v)
		where += fmt.Sprintf(` AND type=$%d`, len(args))
	}
	args = append(args, limit+1)
	rows, err := s.pool.Query(r.Context(), `SELECT e.id, e.created_at, e.instance_id, i.name, e.level, e.type, e.message, e.data
		FROM event_logs e LEFT JOIN instances i ON i.id=e.instance_id WHERE `+prefixCols(where, "e.")+
		fmt.Sprintf(` ORDER BY e.created_at DESC, e.id DESC LIMIT $%d`, len(args)), args...)
	if err != nil {
		dbErr(w, err)
		return
	}
	defer rows.Close()
	type row struct {
		ID       int64           `json:"id"`
		At       time.Time       `json:"created_at"`
		Instance *int            `json:"instance_id"`
		InstName *string         `json:"instance_name"`
		Level    string          `json:"level"`
		Type     string          `json:"type"`
		Message  string          `json:"message"`
		Data     json.RawMessage `json:"data"`
	}
	out := []row{}
	for rows.Next() {
		var x row
		var data []byte
		if rows.Scan(&x.ID, &x.At, &x.Instance, &x.InstName, &x.Level, &x.Type, &x.Message, &data) == nil {
			if len(data) > 0 {
				x.Data = data
			}
			out = append(out, x)
		}
	}
	var next *string
	if len(out) > limit {
		out = out[:limit]
		next = ptr(encodeCursor(out[limit-1].At, out[limit-1].ID))
	}
	writeJSON(w, 200, page{Data: out, NextCursor: next})
}

func (s *Server) webhookLogs(w http.ResponseWriter, r *http.Request) {
	limit := limitParam(r, 50, 500)
	where, args := logFilter(r, []any{}, `created_at > now() - interval '90 days'`)
	if r.URL.Query().Get("status") == "error" {
		where += ` AND (status_code IS NULL OR status_code >= 300)`
	}
	args = append(args, limit+1)
	rows, err := s.pool.Query(r.Context(), `SELECT w.id, w.created_at, w.instance_id, w.event, w.url, w.status_code, w.attempt, w.latency_ms, w.error
		FROM webhook_logs w WHERE `+prefixCols(where, "w.")+fmt.Sprintf(` ORDER BY w.created_at DESC, w.id DESC LIMIT $%d`, len(args)), args...)
	if err != nil {
		dbErr(w, err)
		return
	}
	defer rows.Close()
	type row struct {
		ID       int64     `json:"id"`
		At       time.Time `json:"created_at"`
		Instance int       `json:"instance_id"`
		Event    string    `json:"event"`
		URL      string    `json:"url"`
		Status   *int      `json:"status_code"`
		Attempt  int       `json:"attempt"`
		Latency  *int      `json:"latency_ms"`
		Error    *string   `json:"error"`
	}
	out := []row{}
	for rows.Next() {
		var x row
		if rows.Scan(&x.ID, &x.At, &x.Instance, &x.Event, &x.URL, &x.Status, &x.Attempt, &x.Latency, &x.Error) == nil {
			out = append(out, x)
		}
	}
	var next *string
	if len(out) > limit {
		out = out[:limit]
		next = ptr(encodeCursor(out[limit-1].At, out[limit-1].ID))
	}
	writeJSON(w, 200, page{Data: out, NextCursor: next})
}

func (s *Server) auditLogs(w http.ResponseWriter, r *http.Request) {
	limit := limitParam(r, 50, 500)
	args := []any{}
	where := `true`
	if ts, id, ok := decodeCursor(r.URL.Query().Get("cursor")); ok {
		args = append(args, ts, id)
		where = `(a.created_at, a.id) < ($1, $2)`
	}
	args = append(args, limit+1)
	rows, err := s.pool.Query(r.Context(), `SELECT a.id, a.created_at, a.action, a.target, a.data, a.ip, u.name, k.name
		FROM audit_logs a LEFT JOIN users u ON u.id=a.user_id LEFT JOIN api_keys k ON k.id=a.api_key_id
		WHERE `+where+fmt.Sprintf(` ORDER BY a.created_at DESC, a.id DESC LIMIT $%d`, len(args)), args...)
	if err != nil {
		dbErr(w, err)
		return
	}
	defer rows.Close()
	type row struct {
		ID      int64           `json:"id"`
		At      time.Time       `json:"created_at"`
		Action  string          `json:"action"`
		Target  *string         `json:"target"`
		Data    json.RawMessage `json:"data"`
		IP      *string         `json:"ip"`
		User    *string         `json:"user_name"`
		KeyName *string         `json:"api_key_name"`
	}
	out := []row{}
	for rows.Next() {
		var x row
		var data []byte
		if rows.Scan(&x.ID, &x.At, &x.Action, &x.Target, &data, &x.IP, &x.User, &x.KeyName) == nil {
			if len(data) > 0 {
				x.Data = data
			}
			out = append(out, x)
		}
	}
	var next *string
	if len(out) > limit {
		out = out[:limit]
		next = ptr(encodeCursor(out[limit-1].At, out[limit-1].ID))
	}
	writeJSON(w, 200, page{Data: out, NextCursor: next})
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	out := map[string]any{}
	byStatus := map[string]int{}
	rows, err := s.pool.Query(ctx, `SELECT status, count(*) FROM instances GROUP BY status`)
	if err == nil {
		for rows.Next() {
			var st string
			var n int
			if rows.Scan(&st, &n) == nil {
				byStatus[st] = n
			}
		}
		rows.Close()
	}
	total := 0
	for _, n := range byStatus {
		total += n
	}
	out["instances"] = map[string]any{"total": total, "by_status": byStatus}
	var sent, failed, queued int64
	_ = s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status='sent'), count(*) FILTER (WHERE status='failed'), count(*) FILTER (WHERE status='queued')
		FROM send_jobs WHERE created_at >= date_trunc('day', now())`).Scan(&sent, &failed, &queued)
	out["sends_today"] = map[string]any{"sent": sent, "failed": failed, "queued": queued}
	var req24, err24 int64
	var p95 *float64
	_ = s.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE status>=400), percentile_cont(0.95) WITHIN GROUP (ORDER BY latency_ms)
		FROM api_logs WHERE created_at > now()-interval '24 hours'`).Scan(&req24, &err24, &p95)
	out["api_24h"] = map[string]any{"requests": req24, "errors": err24, "p95_latency_ms": p95}
	var msgsToday int64
	_ = s.pool.QueryRow(ctx, `SELECT count(*) FROM messages WHERE ts >= date_trunc('day', now())`).Scan(&msgsToday)
	out["messages_today"] = msgsToday
	var contacts, withPhone int64
	_ = s.pool.QueryRow(ctx, `SELECT count(*), count(phone) FROM contacts c WHERE `+relevantSQL("c")).Scan(&contacts, &withPhone)
	out["contacts"] = map[string]any{"total": contacts, "with_phone": withPhone}
	// envios por dia (7 dias)
	series := []map[string]any{}
	rows, err = s.pool.Query(ctx, `SELECT d::date, COALESCE(count(j.id) FILTER (WHERE j.status='sent'),0)
		FROM generate_series(date_trunc('day', now())-interval '6 days', date_trunc('day', now()), interval '1 day') d
		LEFT JOIN send_jobs j ON j.created_at >= d AND j.created_at < d + interval '1 day' GROUP BY d ORDER BY d`)
	if err == nil {
		for rows.Next() {
			var d time.Time
			var n int64
			if rows.Scan(&d, &n) == nil {
				series = append(series, map[string]any{"date": d.Format("2006-01-02"), "sent": n})
			}
		}
		rows.Close()
	}
	out["sends_last_7_days"] = series
	out["dropped_logs"] = s.logs.Dropped.Load()
	writeJSON(w, 200, out)
}
