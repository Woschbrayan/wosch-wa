// Package engine mantém as sessões do WhatsApp (whatsmeow) vivas.
// Regra de ouro: o engine não grava mensagens no banco. Ele publica eventos normalizados
// no NATS e o ingestor grava em lote. Só atualiza a linha da própria instância (status/lease).
package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/nats-io/nats.go"
	"go.mau.fi/whatsmeow/proto/waCompanionReg"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"github.com/wosch/wosch-wa/internal/bus"
	"github.com/wosch/wosch-wa/internal/config"
	"github.com/wosch/wosch-wa/internal/domain"
	"github.com/wosch/wosch-wa/internal/logs"
)

type Manager struct {
	cfg       config.Config
	pool      *pgxpool.Pool
	bus       *bus.Bus
	logs      *logs.Writer
	container *sqlstore.Container

	mu       sync.Mutex
	sessions map[int]*Session
	pairMu   sync.Mutex    // DeviceProps é global no whatsmeow: protege durante o pareamento
	syncSem  chan struct{} // limita history syncs simultâneos
}

func NewManager(cfg config.Config, pool *pgxpool.Pool, b *bus.Bus, lw *logs.Writer) *Manager {
	return &Manager{cfg: cfg, pool: pool, bus: b, logs: lw, sessions: map[int]*Session{},
		syncSem: make(chan struct{}, max(1, cfg.SyncConcurrency))}
}

func (m *Manager) Start(ctx context.Context) error {
	sqlDB, err := sql.Open("pgx", m.cfg.DatabaseURL)
	if err != nil {
		return err
	}
	sqlDB.SetMaxOpenConns(int(m.cfg.DBMaxConns))
	m.container = sqlstore.NewWithDB(sqlDB, "postgres", newWALogger("store"))
	if err := m.container.Upgrade(ctx); err != nil {
		return fmt.Errorf("upgrade whatsmeow store: %w", err)
	}

	store.SetOSInfo("Wosch WA", [3]uint32{1, 0, 0})
	store.DeviceProps.PlatformType = waCompanionReg.DeviceProps_DESKTOP.Enum()

	// Pareamentos interrompidos (engine reiniciou no meio) voltam para "desligado".
	_, _ = m.pool.Exec(ctx, `UPDATE instances SET status='disconnected', status_reason='pareamento interrompido', desired_on=false,
		worker_id=NULL, lease_until=NULL WHERE wa_jid IS NULL AND status IN ('pairing','connecting')
		AND (worker_id=$1 OR lease_until IS NULL OR lease_until<now())`, m.cfg.WorkerID)

	// Qualquer engine com capacidade pode assumir uma instância nova (queue group).
	if _, err := m.bus.NC.QueueSubscribe("ctl.claim", "engines", m.handleClaim); err != nil {
		return err
	}
	go m.leaseLoop(ctx)
	slog.Info("engine iniciado", "worker", m.cfg.WorkerID, "capacidade", m.cfg.WorkerCapacity)
	return nil
}

// Stop desconecta tudo e libera os leases para outro engine assumir imediatamente.
func (m *Manager) Stop() {
	m.mu.Lock()
	ids := make([]int, 0, len(m.sessions))
	for id, s := range m.sessions {
		s.stop()
		ids = append(ids, id)
	}
	m.sessions = map[int]*Session{}
	m.mu.Unlock()
	if len(ids) > 0 {
		_, _ = m.pool.Exec(context.Background(), `UPDATE instances SET worker_id=NULL, lease_until=NULL WHERE worker_id=$1`, m.cfg.WorkerID)
	}
}

func (m *Manager) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}

func (m *Manager) get(id int) *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions[id]
}

func (m *Manager) remove(id int) {
	m.mu.Lock()
	delete(m.sessions, id)
	m.mu.Unlock()
}

// claim tenta pegar o lease da instância de forma atômica.
func (m *Manager) claim(ctx context.Context, id int) (bool, error) {
	tag, err := m.pool.Exec(ctx, `UPDATE instances SET worker_id=$1, lease_until=now()+$2::interval
		WHERE id=$3 AND (worker_id IS NULL OR worker_id=$1 OR lease_until IS NULL OR lease_until<now())`,
		m.cfg.WorkerID, fmt.Sprintf("%d seconds", int(m.cfg.LeaseTTL.Seconds())), id)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

func (m *Manager) release(id int, keepDesired bool) {
	_, _ = m.pool.Exec(context.Background(), `UPDATE instances SET worker_id=NULL, lease_until=NULL, desired_on=$2 WHERE id=$1`, id, keepDesired)
}

func (m *Manager) leaseLoop(ctx context.Context) {
	t := time.NewTicker(m.cfg.LeaseTTL / 3)
	defer t.Stop()
	m.tick(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.tick(ctx)
		}
	}
}

func (m *Manager) tick(ctx context.Context) {
	m.mu.Lock()
	owned := make([]int32, 0, len(m.sessions))
	for id := range m.sessions {
		owned = append(owned, int32(id))
	}
	m.mu.Unlock()
	ttl := fmt.Sprintf("%d seconds", int(m.cfg.LeaseTTL.Seconds()))
	if len(owned) > 0 {
		_, err := m.pool.Exec(ctx, `UPDATE instances SET lease_until=now()+$2::interval WHERE worker_id=$1 AND id=ANY($3)`, m.cfg.WorkerID, ttl, owned)
		if err != nil {
			slog.Error("renovar lease", "err", err)
		}
	}
	free := m.cfg.WorkerCapacity - len(owned)
	if free <= 0 {
		return
	}
	rows, err := m.pool.Query(ctx, `SELECT id FROM instances WHERE desired_on AND wa_jid IS NOT NULL
		AND (worker_id IS NULL OR lease_until IS NULL OR lease_until<now() OR worker_id=$1) AND NOT (id=ANY($2))
		ORDER BY id LIMIT $3`, m.cfg.WorkerID, owned, free)
	if err != nil {
		slog.Error("buscar instâncias livres", "err", err)
		return
	}
	var ids []int
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		ok, err := m.claim(ctx, id)
		if err != nil || !ok {
			continue
		}
		if _, err := m.startSession(ctx, id, nil); err != nil {
			slog.Warn("não foi possível iniciar sessão", "instance", id, "err", err)
			m.release(id, true)
		}
	}
}

type instanceRow struct {
	ID          int
	WaJID       *string
	WaDevice    *string
	HistoryDays int
	Settings    domain.InstanceSettings
	ProxyURL    *string
}

func (m *Manager) loadInstance(ctx context.Context, id int) (*instanceRow, error) {
	var r instanceRow
	var raw []byte
	err := m.pool.QueryRow(ctx, `SELECT id, wa_jid, wa_device, history_days, settings, proxy_url FROM instances WHERE id=$1`, id).
		Scan(&r.ID, &r.WaJID, &r.WaDevice, &r.HistoryDays, &raw, &r.ProxyURL)
	if err != nil {
		return nil, err
	}
	r.Settings = domain.DefaultSettings()
	_ = json.Unmarshal(raw, &r.Settings)
	return &r, nil
}

type PairRequest struct {
	Method string `json:"method"` // qr | code
	Phone  string `json:"phone,omitempty"`
}

type claimReq struct {
	InstanceID int          `json:"instance_id"`
	Pair       *PairRequest `json:"pair,omitempty"`
}

func (m *Manager) handleClaim(msg *nats.Msg) {
	var req claimReq
	if err := json.Unmarshal(msg.Data, &req); err != nil {
		bus.Fail(msg, 400, err)
		return
	}
	if s := m.get(req.InstanceID); s != nil {
		bus.Fail(msg, 409, errors.New("instância já está ativa neste engine"))
		return
	}
	if m.count() >= m.cfg.WorkerCapacity {
		bus.Fail(msg, 503, errors.New("engine sem capacidade"))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ok, err := m.claim(ctx, req.InstanceID)
	if err != nil {
		bus.Fail(msg, 500, err)
		return
	}
	if !ok {
		bus.Fail(msg, 409, errors.New("instância está ativa em outro engine"))
		return
	}
	_, _ = m.pool.Exec(ctx, `UPDATE instances SET desired_on=true WHERE id=$1`, req.InstanceID)
	s, err := m.startSession(ctx, req.InstanceID, req.Pair)
	if err != nil {
		m.release(req.InstanceID, false)
		bus.Fail(msg, 400, err)
		return
	}
	bus.OK(msg, s.waitFirstCode(10*time.Second))
}

// startSession cria o client whatsmeow, assina os comandos e a fila de envio da instância.
func (m *Manager) startSession(ctx context.Context, id int, pair *PairRequest) (*Session, error) {
	inst, err := m.loadInstance(ctx, id)
	if err != nil {
		return nil, err
	}
	var device *store.Device
	if inst.WaDevice != nil && *inst.WaDevice != "" {
		if jid, err := types.ParseJID(*inst.WaDevice); err == nil {
			if device, err = m.container.GetDevice(ctx, jid); err != nil {
				return nil, err
			}
		}
	}
	if device == nil && inst.WaJID != nil && *inst.WaJID != "" {
		jid, err := types.ParseJID(*inst.WaJID)
		if err == nil {
			device, err = m.container.GetDevice(ctx, jid)
			if err != nil {
				return nil, err
			}
			if device == nil {
				// o whatsmeow grava a sessão com o JID do aparelho (número:N@s.whatsapp.net)
				all, err := m.container.GetAllDevices(ctx)
				if err != nil {
					return nil, err
				}
				// só adota pelo número se houver exatamente um aparelho dele sem dono (o mesmo número pode estar em várias instâncias)
				var match []*store.Device
				for _, d := range all {
					if d.ID != nil && d.ID.User == jid.User {
						var owner *int
						_ = m.pool.QueryRow(ctx, `SELECT id FROM instances WHERE wa_device=$1 AND id<>$2`, d.ID.String(), id).Scan(&owner)
						if owner == nil {
							match = append(match, d)
						}
					}
				}
				if len(match) == 1 {
					device = match[0]
				}
			}
		}
	}
	if device == nil {
		if pair == nil {
			_, _ = m.pool.Exec(ctx, `UPDATE instances SET status='disconnected', status_reason='sessão não encontrada, pareie novamente', desired_on=false WHERE id=$1`, id)
			return nil, errors.New("instância sem sessão: conecte por QR code ou código")
		}
		device = m.container.NewDevice()
	} else if pair != nil {
		return nil, errors.New("instância já pareada; use restart ou logout antes de parear de novo")
	}

	s := newSession(m, inst, device)
	if err := s.subscribe(ctx); err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.sessions[id] = s
	m.mu.Unlock()

	if pair != nil {
		m.pairMu.Lock()
		store.DeviceProps.RequireFullSync = proto.Bool(inst.Settings.SyncFullHistory)
		days := uint32(inst.HistoryDays)
		store.DeviceProps.HistorySyncConfig.FullSyncDaysLimit = &days
		err = s.startPairing(pair)
		m.pairMu.Unlock()
	} else {
		err = s.connect()
	}
	if err != nil {
		s.stop()
		m.remove(id)
		return nil, err
	}
	return s, nil
}
