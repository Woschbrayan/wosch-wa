// Package logs grava logs de API, eventos e webhooks em lote e de forma assíncrona.
// Nunca bloqueia a requisição: se o buffer encher, o log é descartado e contado.
package logs

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type APILog struct {
	TS        time.Time
	Method    string
	Route     string
	Path      string
	Status    int
	LatencyMs int
	APIKeyID  *int64
	UserID    *int64
	Instance  *int
	IP        string
	Request   string
	Error     string
}

type EventLog struct {
	TS       time.Time
	Instance *int
	Level    string
	Type     string
	Message  string
	Data     any
}

type WebhookLog struct {
	TS        time.Time
	Instance  int
	Event     string
	URL       string
	Status    int
	Attempt   int
	LatencyMs int
	Error     string
}

type Writer struct {
	pool    *pgxpool.Pool
	api     chan APILog
	events  chan EventLog
	hooks   chan WebhookLog
	Dropped atomic.Int64
}

func NewWriter(pool *pgxpool.Pool) *Writer {
	return &Writer{pool: pool, api: make(chan APILog, 20000), events: make(chan EventLog, 20000), hooks: make(chan WebhookLog, 20000)}
}

func (w *Writer) API(l APILog) {
	select {
	case w.api <- l:
	default:
		w.Dropped.Add(1)
	}
}

func (w *Writer) Event(inst int, level, typ, msg string, data any) {
	var ip *int
	if inst > 0 {
		ip = &inst
	}
	select {
	case w.events <- EventLog{TS: time.Now(), Instance: ip, Level: level, Type: typ, Message: msg, Data: data}:
	default:
		w.Dropped.Add(1)
	}
}

func (w *Writer) Webhook(l WebhookLog) {
	select {
	case w.hooks <- l:
	default:
		w.Dropped.Add(1)
	}
}

// Run descarrega os buffers a cada segundo ou a cada 500 linhas, usando COPY.
func (w *Writer) Run(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var apiBuf []APILog
	var evBuf []EventLog
	var hkBuf []WebhookLog
	flush := func() {
		fctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if len(apiBuf) > 0 {
			rows := make([][]any, len(apiBuf))
			for i, l := range apiBuf {
				rows[i] = []any{l.TS, l.Method, l.Route, l.Path, l.Status, l.LatencyMs, l.APIKeyID, l.UserID, l.Instance, l.IP, nullStr(l.Request), nullStr(l.Error)}
			}
			if _, err := w.pool.CopyFrom(fctx, pgx.Identifier{"api_logs"},
				[]string{"created_at", "method", "route", "path", "status", "latency_ms", "api_key_id", "user_id", "instance_id", "ip", "request", "error"},
				pgx.CopyFromRows(rows)); err != nil {
				slog.Error("falha ao gravar api_logs", "err", err)
			}
			apiBuf = apiBuf[:0]
		}
		if len(evBuf) > 0 {
			rows := make([][]any, len(evBuf))
			for i, l := range evBuf {
				var data []byte
				if l.Data != nil {
					data, _ = json.Marshal(l.Data)
				}
				rows[i] = []any{l.TS, l.Instance, l.Level, l.Type, l.Message, data}
			}
			if _, err := w.pool.CopyFrom(fctx, pgx.Identifier{"event_logs"},
				[]string{"created_at", "instance_id", "level", "type", "message", "data"}, pgx.CopyFromRows(rows)); err != nil {
				slog.Error("falha ao gravar event_logs", "err", err)
			}
			evBuf = evBuf[:0]
		}
		if len(hkBuf) > 0 {
			rows := make([][]any, len(hkBuf))
			for i, l := range hkBuf {
				var sc *int
				if l.Status > 0 {
					sc = &l.Status
				}
				rows[i] = []any{l.TS, l.Instance, l.Event, l.URL, sc, l.Attempt, l.LatencyMs, nullStr(l.Error)}
			}
			if _, err := w.pool.CopyFrom(fctx, pgx.Identifier{"webhook_logs"},
				[]string{"created_at", "instance_id", "event", "url", "status_code", "attempt", "latency_ms", "error"}, pgx.CopyFromRows(rows)); err != nil {
				slog.Error("falha ao gravar webhook_logs", "err", err)
			}
			hkBuf = hkBuf[:0]
		}
	}
	for {
		select {
		case <-ctx.Done():
			flush()
			return
		case l := <-w.api:
			apiBuf = append(apiBuf, l)
			if len(apiBuf) >= 500 {
				flush()
			}
		case l := <-w.events:
			evBuf = append(evBuf, l)
			if len(evBuf) >= 500 {
				flush()
			}
		case l := <-w.hooks:
			hkBuf = append(hkBuf, l)
			if len(hkBuf) >= 500 {
				flush()
			}
		case <-tick.C:
			flush()
		}
	}
}

func nullStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Audit grava uma ação administrativa (síncrono: é raro e importante).
func Audit(ctx context.Context, pool *pgxpool.Pool, userID, keyID *int64, action, target string, data any, ip string) {
	var raw []byte
	if data != nil {
		raw, _ = json.Marshal(data)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO audit_logs (user_id, api_key_id, action, target, data, ip) VALUES ($1,$2,$3,$4,$5,$6)`,
		userID, keyID, action, target, raw, ip); err != nil {
		slog.Error("audit", "err", err)
	}
}
