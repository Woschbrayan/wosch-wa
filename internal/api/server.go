// Package api expõe a API REST v1, o WebSocket de eventos, a especificação OpenAPI e o painel.
package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wosch/wosch-wa/internal/auth"
	"github.com/wosch/wosch-wa/internal/bus"
	"github.com/wosch/wosch-wa/internal/config"
	"github.com/wosch/wosch-wa/internal/logs"
	"github.com/wosch/wosch-wa/internal/webhook"
)

type Server struct {
	cfg   config.Config
	pool  *pgxpool.Pool
	bus   *bus.Bus
	logs  *logs.Writer
	hooks *webhook.Dispatcher
	hub   *Hub
	web   fs.FS

	keyTouchMu sync.Mutex
	keyTouch   map[int64]time.Time

	avMu       sync.Mutex
	avInflight map[string]chan struct{}
}

func NewServer(cfg config.Config, pool *pgxpool.Pool, b *bus.Bus, lw *logs.Writer, hooks *webhook.Dispatcher, web fs.FS) *Server {
	return &Server{cfg: cfg, pool: pool, bus: b, logs: lw, hooks: hooks, web: web, hub: NewHub(b), keyTouch: map[int64]time.Time{},
		avInflight: map[string]chan struct{}{}}
}

func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(s.recoverer)
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		dbOK := s.pool.Ping(ctx) == nil
		writeJSON(w, http.StatusOK, map[string]any{"ok": dbOK, "database": dbOK, "nats": s.bus.NC.IsConnected(), "worker": s.cfg.WorkerID})
	})
	r.Get("/openapi.json", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, OpenAPI(s.cfg.PublicURL))
	})

	r.Route("/api/v1", func(r chi.Router) {
		r.Use(s.requestLog)
		r.Post("/auth/login", s.login)
		r.Get("/ws", s.ws)

		r.Group(func(r chi.Router) {
			r.Use(s.authenticate)
			r.Post("/auth/logout", s.logout)
			r.Get("/auth/me", s.me)
			r.Get("/stats", s.stats)

			// usuários e chaves (admin)
			r.With(s.require("admin")).Get("/users", s.listUsers)
			r.With(s.require("admin")).Post("/users", s.createUser)
			r.With(s.require("admin")).Patch("/users/{userId}", s.updateUser)
			r.Get("/api-keys", s.listKeys)
			r.With(s.require("keys:write")).Post("/api-keys", s.createKey)
			r.With(s.require("keys:write")).Delete("/api-keys/{keyId}", s.revokeKey)

			// instâncias
			r.With(s.require("instances:read")).Get("/instances", s.listInstances)
			r.With(s.require("instances:write")).Post("/instances", s.createInstance)
			r.Route("/instances/{id}", func(r chi.Router) {
				r.Use(s.instanceAccess)
				r.With(s.require("instances:read")).Get("/", s.getInstance)
				r.With(s.require("instances:write")).Patch("/", s.updateInstance)
				r.With(s.require("instances:write")).Delete("/", s.deleteInstance)
				r.With(s.require("instances:write")).Post("/connect", s.connectInstance)
				r.With(s.require("instances:read")).Get("/qr", s.qrInstance)
				r.With(s.require("instances:read")).Get("/status", s.statusInstance)
				r.With(s.require("instances:write")).Post("/logout", s.cmdSimple("logout"))
				r.With(s.require("instances:write")).Post("/restart", s.cmdSimple("restart"))
				r.With(s.require("instances:write")).Post("/disconnect", s.disconnectInstance)
				r.With(s.require("instances:write")).Post("/webhook/test", s.testWebhook)
				r.With(s.require("instances:write")).Post("/sync/contacts", s.cmdSimple("sync.contacts"))
				r.With(s.require("instances:write")).Post("/sync/groups", s.cmdSimple("sync.groups"))

				// dados (lidos do banco)
				r.With(s.require("messages:read")).Get("/chats", s.listChats)
				r.With(s.require("messages:read")).Get("/chats/{chatId}", s.getChat)
				r.With(s.require("messages:read")).Get("/chats/{chatId}/messages", s.listMessages)
				r.With(s.require("messages:write")).Post("/chats/{chatId}/history", s.requestHistory)
				r.With(s.require("messages:write")).Post("/chats/read", s.cmdProxy("read"))
				r.With(s.require("messages:read")).Get("/messages", s.listAllMessages)
				r.With(s.require("messages:read")).Get("/messages/{waId}/media", s.downloadMedia)
				r.With(s.require("contacts:read")).Get("/contacts", s.listContacts)
				r.With(s.require("contacts:read")).Post("/contacts/check", s.cmdProxy("check_numbers"))
				r.With(s.require("contacts:read")).Get("/contacts/{jid}/photo", s.profilePhoto)
				r.With(s.require("contacts:read")).Get("/labels", s.listLabels)
				r.With(s.require("contacts:read")).Get("/avatar/{jid}", s.avatar)
				r.With(s.require("messages:read")).Get("/stories", s.listStatus)
				r.With(s.require("contacts:read")).Get("/coverage", s.coverage)
				r.With(s.require("messages:read")).Get("/channels", s.listChannels)
				r.With(s.require("messages:write")).Post("/channels/{jid}/sync", s.syncChannel)
				r.With(s.require("instances:write")).Post("/sync/appstate", s.cmdSimple("sync.appstate"))
				r.With(s.require("contacts:read")).Get("/export/{kind}", s.export)

				// envio
				r.With(s.require("messages:send")).Post("/messages/bulk", s.sendBulk)
				r.With(s.require("messages:send")).Post("/messages/{type}", s.sendMessage)
				r.With(s.require("messages:read")).Get("/jobs/{jobId}", s.getJob)
				r.With(s.require("messages:send")).Post("/presence", s.cmdProxy("presence"))

				// grupos
				r.With(s.require("groups:read")).Get("/groups", s.listGroups)
				r.With(s.require("groups:write")).Post("/groups", s.cmdProxy("groups.create"))
				r.With(s.require("groups:read")).Get("/groups/{jid}", s.groupCmd("groups.info"))
				r.With(s.require("groups:write")).Patch("/groups/{jid}", s.groupCmd("groups.update"))
				r.With(s.require("groups:write")).Post("/groups/{jid}/participants", s.groupCmd("groups.participants"))
				r.With(s.require("groups:read")).Get("/groups/{jid}/invite", s.groupCmd("groups.invite"))
				r.With(s.require("groups:write")).Post("/groups/{jid}/leave", s.groupCmd("groups.leave"))
			})

			// logs
			r.With(s.require("logs:read")).Get("/logs/api", s.apiLogs)
			r.With(s.require("logs:read")).Get("/logs/events", s.eventLogs)
			r.With(s.require("logs:read")).Get("/logs/webhooks", s.webhookLogs)
			r.With(s.require("admin")).Get("/logs/audit", s.auditLogs)
		})
	})

	// painel (SPA embutida)
	fileServer := http.FileServer(http.FS(s.web))
	r.Get("/*", func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if f, err := s.web.Open(p); err == nil {
				f.Close()
				if strings.HasPrefix(p, "assets/") {
					w.Header().Set("Cache-Control", "no-cache")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}
		idx, _ := fs.ReadFile(s.web, "index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(idx)
	})
	return r
}

// ---------- principal / autenticação ----------

type Principal struct {
	UserID    *int64
	KeyID     *int64
	Name      string
	Email     string
	Role      string
	Scopes    []string
	Instances []int // nil = todas
}

type ctxKey int

const principalKey ctxKey = 1

func principal(r *http.Request) *Principal {
	p, _ := r.Context().Value(principalKey).(*Principal)
	return p
}

func (p *Principal) has(scope string) bool {
	if p.Role == "admin" {
		return true
	}
	if scope == "admin" {
		return false
	}
	if p.UserID != nil && p.KeyID == nil {
		// usuários do painel: operator faz tudo menos admin; viewer só leitura
		if p.Role == "operator" {
			return true
		}
		return strings.HasSuffix(scope, ":read")
	}
	return slices.Contains(p.Scopes, "*") || slices.Contains(p.Scopes, scope) ||
		(strings.HasSuffix(scope, ":read") && slices.Contains(p.Scopes, strings.TrimSuffix(scope, ":read")+":write"))
}

func (p *Principal) canInstance(id int) bool {
	return p.Instances == nil || slices.Contains(p.Instances, id)
}

func tokenFrom(r *http.Request) string {
	if k := r.Header.Get("X-API-Key"); k != "" {
		return k
	}
	if a := r.Header.Get("Authorization"); strings.HasPrefix(a, "Bearer ") {
		return strings.TrimPrefix(a, "Bearer ")
	}
	if c, err := r.Cookie("wosch_session"); err == nil {
		return c.Value
	}
	if t := r.URL.Query().Get("token"); t != "" && strings.HasSuffix(r.URL.Path, "/ws") {
		return t
	}
	return ""
}

func (s *Server) resolvePrincipal(ctx context.Context, token string) (*Principal, error) {
	if token == "" {
		return nil, errors.New("credencial ausente: envie X-API-Key ou Authorization: Bearer")
	}
	h := auth.Hash(token)
	p := &Principal{}
	if strings.HasPrefix(token, "wss_") {
		var uid int64
		err := s.pool.QueryRow(ctx, `SELECT u.id, u.name, u.email, u.role FROM user_sessions s JOIN users u ON u.id=s.user_id
			WHERE s.token_hash=$1 AND s.expires_at>now() AND u.active`, h).Scan(&uid, &p.Name, &p.Email, &p.Role)
		if err != nil {
			return nil, errors.New("sessão inválida ou expirada")
		}
		p.UserID = &uid
		return p, nil
	}
	var kid, uid int64
	var inst []int32
	err := s.pool.QueryRow(ctx, `SELECT k.id, k.name, k.scopes, k.instance_ids, u.id, u.role FROM api_keys k JOIN users u ON u.id=k.created_by
		WHERE k.key_hash=$1 AND k.revoked_at IS NULL AND (k.expires_at IS NULL OR k.expires_at>now()) AND u.active`, h).
		Scan(&kid, &p.Name, &p.Scopes, &inst, &uid, &p.Role)
	if err != nil {
		return nil, errors.New("chave de API inválida, revogada ou expirada")
	}
	if p.Role == "admin" && !slices.Contains(p.Scopes, "*") && !slices.Contains(p.Scopes, "admin") {
		p.Role = "key" // chave com escopo restrito não herda o admin de quem criou
	} else if p.Role != "admin" {
		p.Role = "key"
	}
	if inst != nil {
		p.Instances = make([]int, len(inst))
		for i, v := range inst {
			p.Instances[i] = int(v)
		}
	}
	p.KeyID, p.UserID = &kid, &uid
	return p, nil
}

func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := s.resolvePrincipal(r.Context(), tokenFrom(r))
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "unauthorized", err.Error())
			return
		}
		if p.KeyID != nil {
			s.touchKey(*p.KeyID, clientIP(r))
		}
		if rl, ok := r.Context().Value(reqLogKey).(*reqLogInfo); ok {
			rl.userID, rl.keyID = p.UserID, p.KeyID
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey, p)))
	})
}

// touchKey atualiza last_used_at no máximo uma vez por minuto por chave.
func (s *Server) touchKey(id int64, ip string) {
	s.keyTouchMu.Lock()
	last := s.keyTouch[id]
	if time.Since(last) < time.Minute {
		s.keyTouchMu.Unlock()
		return
	}
	s.keyTouch[id] = time.Now()
	s.keyTouchMu.Unlock()
	go func() {
		_, _ = s.pool.Exec(context.Background(), `UPDATE api_keys SET last_used_at=now(), last_used_ip=$2 WHERE id=$1`, id, ip)
	}()
}

func (s *Server) require(scope string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !principal(r).has(scope) {
				writeErr(w, http.StatusForbidden, "forbidden", "permissão necessária: "+scope)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (s *Server) instanceAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(chi.URLParam(r, "id"))
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid_id", "id da instância inválido")
			return
		}
		if !principal(r).canInstance(id) {
			writeErr(w, http.StatusForbidden, "forbidden", "esta chave não tem acesso a esta instância")
			return
		}
		var exists bool
		_ = s.pool.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM instances WHERE id=$1)`, id).Scan(&exists)
		if !exists {
			writeErr(w, http.StatusNotFound, "not_found", "instância não encontrada")
			return
		}
		if rl, ok := r.Context().Value(reqLogKey).(*reqLogInfo); ok {
			rl.instance = &id
		}
		next.ServeHTTP(w, r)
	})
}

func instID(r *http.Request) int {
	id, _ := strconv.Atoi(chi.URLParam(r, "id"))
	return id
}

// ---------- log de requisições ----------

type reqLogInfo struct {
	userID, keyID *int64
	instance      *int
	errMsg        string
}

const reqLogKey ctxKey = 2

type statusWriter struct {
	http.ResponseWriter
	status int
	errBuf bytes.Buffer
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	if w.status >= 400 && w.errBuf.Len() < 500 {
		w.errBuf.Write(b[:min(len(b), 500)])
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (s *Server) requestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/ws") || strings.Contains(r.URL.Path, "/avatar/") {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		var body string
		if r.Body != nil && r.Method != http.MethodGet && !strings.HasSuffix(r.URL.Path, "/auth/login") {
			raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20*80))
			r.Body = io.NopCloser(bytes.NewReader(raw))
			body = truncateBody(raw)
		}
		info := &reqLogInfo{}
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r.WithContext(context.WithValue(r.Context(), reqLogKey, info)))
		route := r.URL.Path
		if rc := chi.RouteContext(r.Context()); rc != nil && rc.RoutePattern() != "" {
			route = rc.RoutePattern()
		}
		status := sw.status
		if status == 0 {
			status = 200
		}
		errMsg := ""
		if status >= 400 {
			errMsg = sw.errBuf.String()
		}
		s.logs.API(logs.APILog{TS: start, Method: r.Method, Route: route, Path: r.URL.RequestURI(), Status: status,
			LatencyMs: int(time.Since(start).Milliseconds()), APIKeyID: info.keyID, UserID: info.userID, Instance: info.instance,
			IP: clientIP(r), Request: body, Error: errMsg})
	})
}

// truncateBody limita o corpo salvo no log e corta campos base64 grandes.
func truncateBody(raw []byte) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) == nil {
		shrink(m)
		raw, _ = json.Marshal(m)
	}
	if len(raw) > 4000 {
		return string(raw[:4000]) + "…"
	}
	return string(raw)
}

func shrink(m map[string]any) {
	for k, v := range m {
		switch t := v.(type) {
		case string:
			if len(t) > 300 {
				m[k] = t[:60] + "…(" + strconv.Itoa(len(t)) + " caracteres)"
			}
			if k == "password" || k == "webhook_secret" {
				m[k] = "***"
			}
		case map[string]any:
			shrink(t)
		}
	}
}

func clientIP(r *http.Request) string {
	if f := r.Header.Get("X-Forwarded-For"); f != "" {
		return strings.TrimSpace(strings.Split(f, ",")[0])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("panic na requisição", "path", r.URL.Path, "panic", rec)
				writeErr(w, http.StatusInternalServerError, "internal", "erro interno")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// ---------- helpers ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": msg}})
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 80<<20))
	if err := dec.Decode(v); err != nil {
		return errors.New("JSON inválido: " + err.Error())
	}
	return nil
}

func limitParam(r *http.Request, def, max int) int {
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || n <= 0 {
		return def
	}
	return min(n, max)
}

// cursor keyset: base64("<unix nano>|<id>")
func encodeCursor(ts time.Time, id int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(ts.UnixNano(), 10) + "|" + strconv.FormatInt(id, 10)))
}

func decodeCursor(c string) (time.Time, int64, bool) {
	if c == "" {
		return time.Time{}, 0, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, 0, false
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 {
		return time.Time{}, 0, false
	}
	ns, err1 := strconv.ParseInt(parts[0], 10, 64)
	id, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err1 != nil || err2 != nil {
		return time.Time{}, 0, false
	}
	return time.Unix(0, ns).UTC(), id, true
}

func encodeIDCursor(id int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(id, 10)))
}

func decodeIDCursor(c string) int64 {
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return 0
	}
	id, _ := strconv.ParseInt(string(raw), 10, 64)
	return id
}

type page struct {
	Data       any     `json:"data"`
	NextCursor *string `json:"next_cursor"`
}

func dbErr(w http.ResponseWriter, err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "not_found", "registro não encontrado")
		return
	}
	slog.Error("db", "err", err)
	writeErr(w, http.StatusInternalServerError, "database_error", "erro ao consultar o banco")
}

func ptr[T any](v T) *T { return &v }

// pathParam devolve o parâmetro do caminho já decodificado: clientes que codificam o "@"
// do JID (%40) e os que mandam literal chegam ao mesmo valor.
func pathParam(r *http.Request, name string) string {
	v := chi.URLParam(r, name)
	if d, err := url.PathUnescape(v); err == nil {
		return d
	}
	return v
}
