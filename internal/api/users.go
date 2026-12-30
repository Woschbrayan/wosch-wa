package api

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/wosch/wosch-wa/internal/auth"
	"github.com/wosch/wosch-wa/internal/logs"
)

// ---------- login ----------

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "invalid_body", err.Error())
		return
	}
	var id int64
	var hash, name, role string
	err := s.pool.QueryRow(r.Context(), `SELECT id, password_hash, name, role FROM users WHERE lower(email)=lower($1) AND active`, strings.TrimSpace(req.Email)).
		Scan(&id, &hash, &name, &role)
	if err != nil || !auth.CheckPassword(hash, req.Password) {
		time.Sleep(400 * time.Millisecond)
		writeErr(w, 401, "invalid_credentials", "e-mail ou senha incorretos")
		return
	}
	token := auth.NewSessionToken()
	exp := time.Now().Add(s.cfg.SessionTTL)
	if _, err := s.pool.Exec(r.Context(), `INSERT INTO user_sessions (token_hash, user_id, ip, user_agent, expires_at) VALUES ($1,$2,$3,$4,$5)`,
		auth.Hash(token), id, clientIP(r), r.UserAgent(), exp); err != nil {
		dbErr(w, err)
		return
	}
	_, _ = s.pool.Exec(r.Context(), `UPDATE users SET last_login_at=now() WHERE id=$1`, id)
	_, _ = s.pool.Exec(r.Context(), `DELETE FROM user_sessions WHERE expires_at<now()`)
	logs.Audit(r.Context(), s.pool, &id, nil, "auth.login", "", nil, clientIP(r))
	http.SetCookie(w, &http.Cookie{Name: "wosch_session", Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: strings.HasPrefix(s.cfg.PublicURL, "https"), Expires: exp})
	writeJSON(w, 200, map[string]any{"token": token, "expires_at": exp, "user": map[string]any{"id": id, "name": name, "email": req.Email, "role": role}})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if t := tokenFrom(r); strings.HasPrefix(t, "wss_") {
		_, _ = s.pool.Exec(r.Context(), `DELETE FROM user_sessions WHERE token_hash=$1`, auth.Hash(t))
	}
	http.SetCookie(w, &http.Cookie{Name: "wosch_session", Value: "", Path: "/", MaxAge: -1})
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	out := map[string]any{"name": p.Name, "role": p.Role, "type": "user"}
	if p.KeyID != nil {
		out["type"], out["api_key_id"], out["scopes"], out["instance_ids"] = "api_key", *p.KeyID, p.Scopes, p.Instances
	} else {
		out["id"], out["email"] = *p.UserID, p.Email
	}
	writeJSON(w, 200, out)
}

// ---------- usuários ----------

type userOut struct {
	ID          int64      `json:"id"`
	Name        string     `json:"name"`
	Email       string     `json:"email"`
	Role        string     `json:"role"`
	Active      bool       `json:"active"`
	LastLoginAt *time.Time `json:"last_login_at"`
	CreatedAt   time.Time  `json:"created_at"`
	Keys        int        `json:"api_keys"`
}

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	rows, err := s.pool.Query(r.Context(), `SELECT u.id, u.name, u.email, u.role, u.active, u.last_login_at, u.created_at,
		(SELECT count(*) FROM api_keys k WHERE k.created_by=u.id AND k.revoked_at IS NULL) FROM users u ORDER BY u.id`)
	if err != nil {
		dbErr(w, err)
		return
	}
	defer rows.Close()
	out := []userOut{}
	for rows.Next() {
		var u userOut
		if err := rows.Scan(&u.ID, &u.Name, &u.Email, &u.Role, &u.Active, &u.LastLoginAt, &u.CreatedAt, &u.Keys); err == nil {
			out = append(out, u)
		}
	}
	writeJSON(w, 200, map[string]any{"data": out})
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string `json:"name"`
		Email    string `json:"email"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "invalid_body", err.Error())
		return
	}
	if req.Role == "" {
		req.Role = "operator"
	}
	if req.Name == "" || !strings.Contains(req.Email, "@") || len(req.Password) < 8 || !slices.Contains([]string{"admin", "operator", "viewer"}, req.Role) {
		writeErr(w, 422, "validation", "informe nome, e-mail válido, senha com 8+ caracteres e role admin/operator/viewer")
		return
	}
	hash, _ := auth.HashPassword(req.Password)
	var id int64
	if err := s.pool.QueryRow(r.Context(), `INSERT INTO users (name, email, password_hash, role) VALUES ($1,lower($2),$3,$4) RETURNING id`,
		req.Name, req.Email, hash, req.Role).Scan(&id); err != nil {
		if strings.Contains(err.Error(), "unique") {
			writeErr(w, 409, "conflict", "já existe usuário com este e-mail")
			return
		}
		dbErr(w, err)
		return
	}
	p := principal(r)
	logs.Audit(r.Context(), s.pool, p.UserID, p.KeyID, "user.create", "user:"+strconv.FormatInt(id, 10), map[string]any{"email": req.Email, "role": req.Role}, clientIP(r))
	writeJSON(w, 201, map[string]any{"id": id, "name": req.Name, "email": strings.ToLower(req.Email), "role": req.Role})
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "userId"), 10, 64)
	var req struct {
		Name     *string `json:"name"`
		Role     *string `json:"role"`
		Active   *bool   `json:"active"`
		Password *string `json:"password"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "invalid_body", err.Error())
		return
	}
	if req.Role != nil && !slices.Contains([]string{"admin", "operator", "viewer"}, *req.Role) {
		writeErr(w, 422, "validation", "role inválida")
		return
	}
	var hash *string
	if req.Password != nil {
		if len(*req.Password) < 8 {
			writeErr(w, 422, "validation", "senha precisa de 8+ caracteres")
			return
		}
		h, _ := auth.HashPassword(*req.Password)
		hash = &h
	}
	tag, err := s.pool.Exec(r.Context(), `UPDATE users SET name=COALESCE($2,name), role=COALESCE($3,role), active=COALESCE($4,active),
		password_hash=COALESCE($5,password_hash) WHERE id=$1`, id, req.Name, req.Role, req.Active, hash)
	if err != nil {
		dbErr(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		writeErr(w, 404, "not_found", "usuário não encontrado")
		return
	}
	if req.Active != nil && !*req.Active {
		_, _ = s.pool.Exec(r.Context(), `DELETE FROM user_sessions WHERE user_id=$1`, id)
	}
	p := principal(r)
	logs.Audit(r.Context(), s.pool, p.UserID, p.KeyID, "user.update", "user:"+strconv.FormatInt(id, 10),
		map[string]any{"name": req.Name, "role": req.Role, "active": req.Active, "password_changed": req.Password != nil}, clientIP(r))
	writeJSON(w, 200, map[string]any{"updated": true})
}

// ---------- chaves de API ----------

var validScopes = []string{"*", "instances:read", "instances:write", "messages:read", "messages:write", "messages:send",
	"contacts:read", "groups:read", "groups:write", "logs:read", "keys:write"}

type keyOut struct {
	ID          int64      `json:"id"`
	Name        string     `json:"name"`
	Prefix      string     `json:"prefix"`
	Scopes      []string   `json:"scopes"`
	InstanceIDs []int32    `json:"instance_ids"`
	CreatedBy   int64      `json:"created_by"`
	CreatedName string     `json:"created_by_name"`
	CreatedMail string     `json:"created_by_email"`
	LastUsedAt  *time.Time `json:"last_used_at"`
	LastUsedIP  *string    `json:"last_used_ip"`
	ExpiresAt   *time.Time `json:"expires_at"`
	RevokedAt   *time.Time `json:"revoked_at"`
	RevokedBy   *string    `json:"revoked_by_name"`
	CreatedAt   time.Time  `json:"created_at"`
	Requests24h int64      `json:"requests_24h"`
}

func (s *Server) listKeys(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	q := `SELECT k.id, k.name, k.prefix, k.scopes, k.instance_ids, k.created_by, u.name, u.email, k.last_used_at, k.last_used_ip,
		k.expires_at, k.revoked_at, rb.name, k.created_at,
		(SELECT count(*) FROM api_logs l WHERE l.api_key_id=k.id AND l.created_at>now()-interval '24 hours')
		FROM api_keys k JOIN users u ON u.id=k.created_by LEFT JOIN users rb ON rb.id=k.revoked_by`
	args := []any{}
	if p.Role != "admin" {
		q += ` WHERE k.created_by=$1`
		args = append(args, *p.UserID)
	}
	q += ` ORDER BY k.revoked_at NULLS FIRST, k.id DESC`
	rows, err := s.pool.Query(r.Context(), q, args...)
	if err != nil {
		dbErr(w, err)
		return
	}
	defer rows.Close()
	out := []keyOut{}
	for rows.Next() {
		var k keyOut
		if err := rows.Scan(&k.ID, &k.Name, &k.Prefix, &k.Scopes, &k.InstanceIDs, &k.CreatedBy, &k.CreatedName, &k.CreatedMail,
			&k.LastUsedAt, &k.LastUsedIP, &k.ExpiresAt, &k.RevokedAt, &k.RevokedBy, &k.CreatedAt, &k.Requests24h); err == nil {
			out = append(out, k)
		}
	}
	writeJSON(w, 200, map[string]any{"data": out, "available_scopes": validScopes})
}

func (s *Server) createKey(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	var req struct {
		Name          string   `json:"name"`
		Scopes        []string `json:"scopes"`
		InstanceIDs   []int32  `json:"instance_ids"`
		ExpiresInDays int      `json:"expires_in_days"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, 400, "invalid_body", err.Error())
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeErr(w, 422, "validation", "name é obrigatório")
		return
	}
	if len(req.Scopes) == 0 {
		req.Scopes = []string{"*"}
	}
	for _, sc := range req.Scopes {
		if !slices.Contains(validScopes, sc) {
			writeErr(w, 422, "validation", "escopo inválido: "+sc)
			return
		}
	}
	if p.Role != "admin" && slices.Contains(req.Scopes, "*") && p.KeyID != nil {
		writeErr(w, 403, "forbidden", "uma chave restrita não pode criar chave com escopo *")
		return
	}
	var exp *time.Time
	if req.ExpiresInDays > 0 {
		exp = ptr(time.Now().AddDate(0, 0, req.ExpiresInDays))
	}
	if len(req.InstanceIDs) == 0 {
		req.InstanceIDs = nil
	}
	key, prefix := auth.NewAPIKey()
	var id int64
	var created time.Time
	err := s.pool.QueryRow(r.Context(), `INSERT INTO api_keys (name, prefix, key_hash, scopes, instance_ids, created_by, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id, created_at`, req.Name, prefix, auth.Hash(key), req.Scopes, req.InstanceIDs, *p.UserID, exp).Scan(&id, &created)
	if err != nil {
		dbErr(w, err)
		return
	}
	logs.Audit(r.Context(), s.pool, p.UserID, p.KeyID, "api_key.create", "api_key:"+strconv.FormatInt(id, 10),
		map[string]any{"name": req.Name, "scopes": req.Scopes, "instance_ids": req.InstanceIDs}, clientIP(r))
	writeJSON(w, 201, map[string]any{"id": id, "name": req.Name, "key": key, "prefix": prefix, "scopes": req.Scopes,
		"instance_ids": req.InstanceIDs, "expires_at": exp, "created_at": created, "created_by_name": p.Name,
		"warning": "guarde esta chave agora: ela não será exibida novamente"})
}

func (s *Server) revokeKey(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	id, _ := strconv.ParseInt(chi.URLParam(r, "keyId"), 10, 64)
	q := `UPDATE api_keys SET revoked_at=now(), revoked_by=$2 WHERE id=$1 AND revoked_at IS NULL`
	args := []any{id, *p.UserID}
	if p.Role != "admin" {
		q += ` AND created_by=$2`
	}
	tag, err := s.pool.Exec(r.Context(), q, args...)
	if err != nil {
		dbErr(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		writeErr(w, 404, "not_found", "chave não encontrada ou já revogada")
		return
	}
	logs.Audit(r.Context(), s.pool, p.UserID, p.KeyID, "api_key.revoke", "api_key:"+strconv.FormatInt(id, 10), nil, clientIP(r))
	writeJSON(w, 200, map[string]any{"revoked": true})
}
