package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/nats-io/nats.go"

	"github.com/wosch/wosch-wa/internal/bus"
	"github.com/wosch/wosch-wa/internal/webhook"
)

// Hub repassa eventos do NATS (evt.> e live.>) para clientes WebSocket.
type Hub struct {
	bus  *bus.Bus
	mu   sync.RWMutex
	subs map[*wsClient]struct{}
	once sync.Once
}

type wsClient struct {
	p     *Principal
	inst  int // 0 = todas permitidas
	types map[string]bool
	out   chan []byte
}

func NewHub(b *bus.Bus) *Hub { return &Hub{bus: b, subs: map[*wsClient]struct{}{}} }

func (h *Hub) start() {
	h.once.Do(func() {
		handler := func(m *nats.Msg) {
			parts := strings.SplitN(m.Subject, ".", 3)
			if len(parts) < 3 {
				return
			}
			inst, _ := strconv.Atoi(parts[1])
			typ := parts[2]
			h.mu.RLock()
			if len(h.subs) == 0 {
				h.mu.RUnlock()
				return
			}
			payload := webhook.StripRaw(m.Data)
			for c := range h.subs {
				if (c.inst != 0 && c.inst != inst) || !c.p.canInstance(inst) {
					continue
				}
				if len(c.types) > 0 && !c.types[typ] {
					continue
				}
				select {
				case c.out <- payload:
				default: // cliente lento: descarta
				}
			}
			h.mu.RUnlock()
		}
		_, _ = h.bus.NC.Subscribe("evt.>", handler)
		_, _ = h.bus.NC.Subscribe("live.>", handler)
	})
}

func (s *Server) ws(w http.ResponseWriter, r *http.Request) {
	p, err := s.resolvePrincipal(r.Context(), tokenFrom(r))
	if err != nil {
		writeErr(w, 401, "unauthorized", err.Error())
		return
	}
	if !p.has("instances:read") {
		writeErr(w, 403, "forbidden", "permissão necessária: instances:read")
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	s.hub.start()
	c := &wsClient{p: p, out: make(chan []byte, 256), types: map[string]bool{}}
	c.inst, _ = strconv.Atoi(r.URL.Query().Get("instance_id"))
	for _, t := range strings.Split(r.URL.Query().Get("events"), ",") {
		if t = strings.TrimSpace(t); t != "" {
			c.types[t] = true
		}
	}
	s.hub.mu.Lock()
	s.hub.subs[c] = struct{}{}
	s.hub.mu.Unlock()
	defer func() {
		s.hub.mu.Lock()
		delete(s.hub.subs, c)
		s.hub.mu.Unlock()
	}()
	ctx := conn.CloseRead(r.Context())
	hello, _ := json.Marshal(map[string]any{"event": "ready", "instance_id": c.inst})
	_ = conn.Write(ctx, websocket.MessageText, hello)
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case msg := <-c.out:
			wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := conn.Write(wctx, websocket.MessageText, msg)
			cancel()
			if err != nil {
				return
			}
		case <-ping.C:
			if err := conn.Ping(ctx); err != nil {
				return
			}
		}
	}
}
