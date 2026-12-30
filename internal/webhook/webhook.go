// Package webhook entrega os eventos para a URL configurada em cada instância.
// Assinatura HMAC-SHA256 no header X-Wosch-Signature; retry com backoff exponencial.
package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/wosch/wosch-wa/internal/bus"
	"github.com/wosch/wosch-wa/internal/domain"
	"github.com/wosch/wosch-wa/internal/logs"
)

const maxAttempts = 6

type Dispatcher struct {
	pool   *pgxpool.Pool
	bus    *bus.Bus
	logs   *logs.Writer
	client *http.Client

	mu    sync.Mutex
	cache map[int]cached
}

type cached struct {
	s   domain.InstanceSettings
	exp time.Time
}

func New(pool *pgxpool.Pool, b *bus.Bus, lw *logs.Writer) *Dispatcher {
	return &Dispatcher{pool: pool, bus: b, logs: lw, cache: map[int]cached{},
		client: &http.Client{Timeout: 10 * time.Second}}
}

// Invalidate força recarregar a configuração (chamado quando o painel salva a instância).
func (d *Dispatcher) Invalidate(inst int) {
	d.mu.Lock()
	delete(d.cache, inst)
	d.mu.Unlock()
}

func (d *Dispatcher) settings(ctx context.Context, inst int) domain.InstanceSettings {
	d.mu.Lock()
	c, ok := d.cache[inst]
	d.mu.Unlock()
	if ok && time.Now().Before(c.exp) {
		return c.s
	}
	s := domain.DefaultSettings()
	var raw []byte
	if err := d.pool.QueryRow(ctx, `SELECT settings FROM instances WHERE id=$1`, inst).Scan(&raw); err == nil {
		_ = json.Unmarshal(raw, &s)
	} else {
		s.WebhookURL = ""
	}
	d.mu.Lock()
	d.cache[inst] = cached{s: s, exp: time.Now().Add(30 * time.Second)}
	d.mu.Unlock()
	return s
}

func (d *Dispatcher) Run(ctx context.Context) error {
	cons, err := d.bus.JS.CreateOrUpdateConsumer(ctx, bus.StreamEvents, jetstream.ConsumerConfig{
		Durable:       "webhook",
		FilterSubject: "evt.>",
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       time.Minute,
		MaxAckPending: 2000,
		MaxDeliver:    maxAttempts,
		DeliverPolicy: jetstream.DeliverNewPolicy,
	})
	if err != nil {
		return err
	}
	sem := make(chan struct{}, 64) // 64 entregas em paralelo: um cliente lento não trava os outros
	_, err = cons.Consume(func(msg jetstream.Msg) {
		sem <- struct{}{}
		go func() {
			defer func() { <-sem }()
			d.deliver(ctx, msg)
		}()
	})
	if err != nil {
		return err
	}
	slog.Info("webhook dispatcher iniciado")
	return nil
}

func (d *Dispatcher) deliver(ctx context.Context, msg jetstream.Msg) {
	var env domain.Envelope
	if err := json.Unmarshal(msg.Data(), &env); err != nil {
		_ = msg.Term()
		return
	}
	st := d.settings(ctx, env.Instance)
	if st.WebhookURL == "" || !slices.Contains(st.WebhookEvents, env.Type) {
		_ = msg.Ack()
		return
	}
	body := stripRaw(env)
	meta, _ := msg.Metadata()
	attempt := 1
	if meta != nil {
		attempt = int(meta.NumDelivered)
	}
	code, latency, err := d.Post(ctx, st.WebhookURL, st.WebhookSecret, env.Type, body)
	logEntry := logs.WebhookLog{TS: time.Now(), Instance: env.Instance, Event: env.Type, URL: st.WebhookURL, Status: code, Attempt: attempt, LatencyMs: latency}
	if err != nil || code >= 300 {
		if err != nil {
			logEntry.Error = err.Error()
		} else {
			logEntry.Error = fmt.Sprintf("HTTP %d", code)
		}
		d.logs.Webhook(logEntry)
		if attempt >= maxAttempts {
			_ = msg.Term()
			return
		}
		_ = msg.NakWithDelay(time.Duration(5<<attempt) * time.Second) // 10s, 20s, 40s, 80s, 160s
		return
	}
	d.logs.Webhook(logEntry)
	_ = msg.Ack()
}

// Post envia o payload assinado. Usado também pelo botão "testar webhook" do painel.
func (d *Dispatcher) Post(ctx context.Context, url, secret, event string, body []byte) (int, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Wosch-WA-Webhook/1.0")
	req.Header.Set("X-Wosch-Event", event)
	if secret != "" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		req.Header.Set("X-Wosch-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	start := time.Now()
	resp, err := d.client.Do(req)
	latency := int(time.Since(start).Milliseconds())
	if err != nil {
		return 0, latency, err
	}
	resp.Body.Close()
	return resp.StatusCode, latency, nil
}

// stripRaw remove o protobuf bruto das mensagens antes de mandar ao cliente.
func stripRaw(env domain.Envelope) []byte {
	if env.Type == domain.EvtMessagesUpsert {
		var msgs []domain.Message
		if json.Unmarshal(env.Data, &msgs) == nil {
			for i := range msgs {
				msgs[i].Raw = nil
			}
			env.Data, _ = json.Marshal(msgs)
		}
	}
	out, _ := json.Marshal(env)
	return out
}

// StripRaw é exportado para o hub de WebSocket.
func StripRaw(raw []byte) []byte {
	var env domain.Envelope
	if json.Unmarshal(raw, &env) != nil {
		return raw
	}
	return stripRaw(env)
}
