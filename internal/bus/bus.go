// Package bus encapsula o NATS JetStream: eventos (evt.>), fila de envio (send.>),
// comandos request/reply (cmd.<inst>.<acao>) e controle entre engines (ctl.>).
package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/wosch/wosch-wa/internal/domain"
)

const (
	StreamEvents = "EVT"
	StreamSend   = "SEND"
)

type Bus struct {
	NC  *nats.Conn
	JS  jetstream.JetStream
	srv *server.Server
}

// Connect conecta a um NATS externo (url) ou sobe um servidor JetStream embutido (url vazia).
func Connect(ctx context.Context, url, dataDir string) (*Bus, error) {
	b := &Bus{}
	if url == "" {
		opts := &server.Options{
			ServerName: "wosch-embedded",
			DontListen: true,
			JetStream:  true,
			StoreDir:   dataDir,
			MaxPayload: 8 * 1024 * 1024,
			NoSigs:     true,
		}
		srv, err := server.NewServer(opts)
		if err != nil {
			return nil, err
		}
		srv.Start()
		if !srv.ReadyForConnections(10 * time.Second) {
			return nil, errors.New("nats embutido não iniciou")
		}
		b.srv = srv
		nc, err := nats.Connect("", nats.InProcessServer(srv), nats.Name("wosch"))
		if err != nil {
			return nil, err
		}
		b.NC = nc
		slog.Info("NATS JetStream embutido iniciado", "dir", dataDir)
	} else {
		nc, err := nats.Connect(url, nats.Name("wosch"), nats.MaxReconnects(-1))
		if err != nil {
			return nil, err
		}
		b.NC = nc
	}
	js, err := jetstream.New(b.NC)
	if err != nil {
		return nil, err
	}
	b.JS = js
	if _, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:       StreamEvents,
		Subjects:   []string{"evt.>"},
		Retention:  jetstream.LimitsPolicy,
		MaxAge:     7 * 24 * time.Hour,
		Storage:    jetstream.FileStorage,
		MaxMsgSize: 8 * 1024 * 1024,
		Duplicates: 2 * time.Minute,
	}); err != nil {
		return nil, fmt.Errorf("stream EVT: %w", err)
	}
	if _, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:       StreamSend,
		Subjects:   []string{"send.>"},
		Retention:  jetstream.WorkQueuePolicy,
		Storage:    jetstream.FileStorage,
		MaxMsgSize: 8 * 1024 * 1024,
	}); err != nil {
		return nil, fmt.Errorf("stream SEND: %w", err)
	}
	return b, nil
}

func (b *Bus) Close() {
	if b.NC != nil {
		_ = b.NC.Drain()
	}
	if b.srv != nil {
		b.srv.Shutdown()
	}
}

// PublishEvent grava o evento no stream (durável). O hub de WebSocket recebe a mesma mensagem via core NATS.
func (b *Bus) PublishEvent(ctx context.Context, inst int, typ string, data any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	env, _ := json.Marshal(domain.Envelope{Instance: inst, Type: typ, TS: time.Now().UTC(), Data: raw})
	_, err = b.JS.Publish(ctx, fmt.Sprintf("evt.%d.%s", inst, typ), env)
	return err
}

// PublishLive envia um evento efêmero (ex.: QR code), só para quem está ouvindo agora.
func (b *Bus) PublishLive(inst int, typ string, data any) {
	raw, _ := json.Marshal(data)
	env, _ := json.Marshal(domain.Envelope{Instance: inst, Type: typ, TS: time.Now().UTC(), Data: raw})
	_ = b.NC.Publish(fmt.Sprintf("live.%d.%s", inst, typ), env)
}

// Command envia um comando ao engine dono da instância e espera a resposta.
func (b *Bus) Command(ctx context.Context, inst int, action string, data any, timeout time.Duration) (*domain.CommandReply, error) {
	var raw json.RawMessage
	if data != nil {
		raw, _ = json.Marshal(data)
	}
	payload, _ := json.Marshal(domain.Command{Action: action, Data: raw})
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	msg, err := b.NC.RequestWithContext(cctx, fmt.Sprintf("cmd.%d.%s", inst, action), payload)
	if err != nil {
		if errors.Is(err, nats.ErrNoResponders) {
			return nil, ErrNotRunning
		}
		return nil, err
	}
	var rep domain.CommandReply
	if err := json.Unmarshal(msg.Data, &rep); err != nil {
		return nil, err
	}
	return &rep, nil
}

var ErrNotRunning = errors.New("instância não está ativa em nenhum engine")

// Control envia uma requisição para qualquer engine disponível (queue group).
func (b *Bus) Control(ctx context.Context, action string, data any, timeout time.Duration) (*domain.CommandReply, error) {
	payload, _ := json.Marshal(data)
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	msg, err := b.NC.RequestWithContext(cctx, "ctl."+action, payload)
	if err != nil {
		if errors.Is(err, nats.ErrNoResponders) {
			return nil, errors.New("nenhum engine disponível")
		}
		return nil, err
	}
	var rep domain.CommandReply
	if err := json.Unmarshal(msg.Data, &rep); err != nil {
		return nil, err
	}
	return &rep, nil
}

// EnqueueSend coloca um envio na fila da instância. replyTo recebe o resultado quando enviado.
func (b *Bus) EnqueueSend(ctx context.Context, inst int, req domain.SendRequest, replyTo string) error {
	raw, _ := json.Marshal(req)
	msg := nats.NewMsg(fmt.Sprintf("send.%d", inst))
	msg.Data = raw
	if replyTo != "" {
		msg.Header.Set("Wosch-Reply", replyTo)
	}
	_, err := b.JS.PublishMsg(ctx, msg)
	return err
}

func Reply(m *nats.Msg, rep domain.CommandReply) {
	raw, _ := json.Marshal(rep)
	_ = m.Respond(raw)
}

func OK(m *nats.Msg, data any) {
	raw, _ := json.Marshal(data)
	Reply(m, domain.CommandReply{OK: true, Data: raw})
}

func Fail(m *nats.Msg, code int, err error) {
	Reply(m, domain.CommandReply{OK: false, Code: code, Error: err.Error()})
}
