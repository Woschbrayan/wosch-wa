package engine

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	qrcode "github.com/skip2/go-qrcode"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"golang.org/x/time/rate"

	"github.com/wosch/wosch-wa/internal/bus"
	"github.com/wosch/wosch-wa/internal/domain"
)

type Session struct {
	id     int
	m      *Manager
	cli    *whatsmeow.Client
	inst   *instanceRow
	ctx    context.Context
	cancel context.CancelFunc

	mu        sync.RWMutex
	settings  domain.InstanceSettings
	qr        domain.QR
	firstCode chan struct{}
	gotCode   sync.Once
	status    string

	cmdSub   *nats.Subscription
	sendCtx  jetstream.ConsumeContext
	limiter  *rate.Limiter
	picLimit *rate.Limiter // consultas de foto de perfil (o WhatsApp limita com rate-overlimit)
	picSem   chan struct{}
	numMu    sync.Mutex
	numCache map[string]types.JID // número digitado -> JID real no WhatsApp
	cmdSem   chan struct{}
	dayCount int
	dayKey   string
	stopped  sync.Once
}

func newSession(m *Manager, inst *instanceRow, device *store.Device) *Session {
	ctx, cancel := context.WithCancel(context.Background())
	cli := whatsmeow.NewClient(device, newWALogger(fmt.Sprintf("inst%d", inst.ID)))
	cli.EnableAutoReconnect = true
	cli.AutomaticMessageRerequestFromPhone = true
	// sem isto o whatsmeow não emite arquivado/fixado/silenciado/agenda na sincronização completa
	cli.EmitAppStateEventsOnFullSync = true
	if inst.ProxyURL != nil && *inst.ProxyURL != "" {
		if err := cli.SetProxyAddress(*inst.ProxyURL); err != nil {
			slog.Warn("proxy inválido", "instance", inst.ID, "err", err)
		}
	}
	s := &Session{id: inst.ID, m: m, cli: cli, inst: inst, ctx: ctx, cancel: cancel,
		settings: inst.Settings, firstCode: make(chan struct{}), picLimit: rate.NewLimiter(5, 8),
		picSem: make(chan struct{}, 3), cmdSem: make(chan struct{}, 64), numCache: map[string]types.JID{}}
	s.applyRate()
	cli.AddEventHandler(s.handleEvent)
	return s
}

func (s *Session) applyRate() {
	rpm := s.settings.RatePerMinute
	if rpm <= 0 {
		rpm = 20
	}
	s.limiter = rate.NewLimiter(rate.Limit(float64(rpm)/60.0), 1)
}

func (s *Session) Settings() domain.InstanceSettings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

func (s *Session) subscribe(ctx context.Context) error {
	// ">" casa ações com ponto (sync.appstate, groups.info, settings.reload...)
	sub, err := s.m.bus.NC.Subscribe(fmt.Sprintf("cmd.%d.>", s.id), s.handleCommand)
	if err != nil {
		return err
	}
	s.cmdSub = sub
	cons, err := s.m.bus.JS.CreateOrUpdateConsumer(ctx, bus.StreamSend, jetstream.ConsumerConfig{
		Durable:       fmt.Sprintf("send-%d", s.id),
		FilterSubject: fmt.Sprintf("send.%d", s.id),
		AckPolicy:     jetstream.AckExplicitPolicy,
		AckWait:       3 * time.Minute,
		MaxAckPending: 1, // garante ordem e um envio por vez por número
		MaxDeliver:    5,
	})
	if err != nil {
		return err
	}
	cc, err := cons.Consume(s.processSend)
	if err != nil {
		return err
	}
	s.sendCtx = cc
	return nil
}

func (s *Session) connect() error {
	s.setStatus("connecting", "")
	return s.cli.Connect()
}

func (s *Session) startPairing(p *PairRequest) error {
	qrChan, err := s.cli.GetQRChannel(s.ctx)
	if err != nil {
		return err
	}
	if err := s.cli.Connect(); err != nil {
		return err
	}
	s.setStatus("pairing", "")
	go func() {
		pairRequested := false
		for item := range qrChan {
			switch item.Event {
			case whatsmeow.QRChannelEventCode:
				png, _ := qrcode.Encode(item.Code, qrcode.Medium, 320)
				s.mu.Lock()
				s.qr.Code = item.Code
				s.qr.PNG = base64.StdEncoding.EncodeToString(png)
				s.qr.ExpiresSec = int(item.Timeout.Seconds())
				s.mu.Unlock()
				if p.Method == "code" && !pairRequested {
					pairRequested = true
					phone := onlyDigits(p.Phone)
					code, err := s.cli.PairPhone(s.ctx, phone, true, whatsmeow.PairClientChrome, "Chrome (Linux)")
					if err != nil {
						s.m.logs.Event(s.id, "error", "pairing", "falha ao gerar código de pareamento: "+err.Error(), nil)
					} else {
						s.mu.Lock()
						s.qr.PairCode = code
						s.mu.Unlock()
					}
				}
				s.m.bus.PublishLive(s.id, domain.EvtQR, s.QR())
				_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtQR, s.QR())
				s.gotCode.Do(func() { close(s.firstCode) })
			case "success":
				s.m.logs.Event(s.id, "info", "pairing", "pareamento concluído", nil)
			case "timeout":
				s.m.logs.Event(s.id, "warn", "pairing", "QR code expirou sem leitura", nil)
				s.setStatus("disconnected", "QR code expirou")
				s.shutdown(false)
			default:
				if item.Error != nil {
					s.m.logs.Event(s.id, "error", "pairing", item.Error.Error(), nil)
				}
			}
		}
	}()
	return nil
}

func (s *Session) QR() domain.QR {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.qr
}

func (s *Session) waitFirstCode(d time.Duration) map[string]any {
	select {
	case <-s.firstCode:
	case <-time.After(d):
	}
	if s.qr.PairCode == "" && s.qr.Code != "" {
		// no método por código o PairPhone roda logo após o primeiro QR
		time.Sleep(1500 * time.Millisecond)
	}
	qr := s.QR()
	return map[string]any{"status": s.getStatus(), "qr": qr.Code, "qr_png_base64": qr.PNG, "pair_code": qr.PairCode, "expires_in": qr.ExpiresSec}
}

func (s *Session) getStatus() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.status
}

func (s *Session) setStatus(status, reason string) {
	s.mu.Lock()
	s.status = status
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	q := `UPDATE instances SET status=$2, status_reason=NULLIF($3,''), last_seen_at=now() WHERE id=$1`
	if status == "connected" {
		q = `UPDATE instances SET status=$2, status_reason=NULLIF($3,''), last_seen_at=now(), connected_at=now() WHERE id=$1`
	}
	_, _ = s.m.pool.Exec(ctx, q, s.id, status, reason)
	conn := domain.Connection{Status: status, Reason: reason}
	if s.cli.Store.ID != nil {
		conn.JID = s.cli.Store.ID.ToNonAD().String()
		conn.LID = s.cli.Store.GetLID().ToNonAD().String()
		conn.PushName = s.cli.Store.PushName
		conn.BusinessName = s.cli.Store.BusinessName
		conn.Platform = s.cli.Store.Platform
	}
	_ = s.m.bus.PublishEvent(ctx, s.id, domain.EvtConnection, conn)
}

// stop encerra a sessão sem deslogar (o lease é liberado pelo chamador).
func (s *Session) stop() {
	s.stopped.Do(func() {
		if s.sendCtx != nil {
			s.sendCtx.Stop()
		}
		if s.cmdSub != nil {
			_ = s.cmdSub.Unsubscribe()
		}
		s.cli.Disconnect()
		s.cancel()
	})
}

// shutdown para a sessão e remove do manager. keepDesired=true deixa outro engine reassumir.
func (s *Session) shutdown(keepDesired bool) {
	go func() {
		s.stop()
		s.m.remove(s.id)
		s.m.release(s.id, keepDesired)
	}()
}

func (s *Session) handleEvent(raw any) {
	switch evt := raw.(type) {
	case *events.Connected:
		s.setStatus("connected", "")
		if s.cli.Store.ID != nil {
			// também reconstitui o vínculo da sessão (wa_jid/wa_device/phone) caso o pareamento não tenha sido gravado
			id := *s.cli.Store.ID
			if _, err := s.m.pool.Exec(context.Background(), `UPDATE instances SET push_name=NULLIF($2,''), business_name=COALESCE(NULLIF($3,''), business_name),
				platform=COALESCE(NULLIF($4,''), platform), wa_lid=COALESCE(NULLIF($5,''), wa_lid),
				wa_jid=$6, wa_device=$7, phone=COALESCE(phone, $8) WHERE id=$1`,
				s.id, s.cli.Store.PushName, s.cli.Store.BusinessName, s.cli.Store.Platform, s.cli.Store.GetLID().ToNonAD().String(),
				id.ToNonAD().String(), id.String(), id.User); err != nil {
				s.m.logs.Event(s.id, "error", "connection", "falha ao gravar dados da sessão: "+err.Error(), nil)
			}
		}
		s.m.logs.Event(s.id, "info", "connection", "conectado ao WhatsApp", nil)
		if s.Settings().AlwaysOnline {
			_ = s.cli.SendPresence(s.ctx, types.PresenceAvailable)
		}
		go s.initialSync()
	case *events.PairSuccess:
		jid := evt.ID.ToNonAD().String()
		if _, err := s.m.pool.Exec(context.Background(), `UPDATE instances SET wa_jid=$2, wa_lid=$3, phone=$4, business_name=NULLIF($5,''), platform=$6, wa_device=$7, desired_on=true WHERE id=$1`,
			s.id, jid, evt.LID.ToNonAD().String(), evt.ID.User, evt.BusinessName, evt.Platform, evt.ID.String()); err != nil {
			s.m.logs.Event(s.id, "error", "pairing", "falha ao gravar o pareamento: "+err.Error(), nil)
		}
		s.publishMappings([]domain.LIDMapping{{LID: evt.LID.ToNonAD().String(), PN: jid, Source: domain.SrcPairing}})
		s.m.logs.Event(s.id, "info", "pairing", "número pareado: "+evt.ID.User, map[string]any{"platform": evt.Platform})
	case *events.LoggedOut:
		s.setStatus("logged_out", fmt.Sprintf("deslogado pelo celular (motivo %d)", evt.Reason))
		s.m.logs.Event(s.id, "warn", "connection", "sessão encerrada pelo celular", map[string]any{"reason": int(evt.Reason)})
		_, _ = s.m.pool.Exec(context.Background(), `UPDATE instances SET wa_jid=NULL, wa_device=NULL WHERE id=$1`, s.id)
		s.shutdown(false)
	case *events.StreamReplaced:
		s.setStatus("replaced", "outra conexão usou esta sessão")
		s.m.logs.Event(s.id, "error", "connection", "sessão substituída por outra conexão", nil)
		s.shutdown(false)
	case *events.TemporaryBan:
		s.setStatus("banned", evt.String())
		s.m.logs.Event(s.id, "error", "connection", "banimento temporário: "+evt.String(), nil)
	case *events.ConnectFailure:
		s.setStatus("failed", fmt.Sprintf("falha de conexão: %v %s", evt.Reason, evt.Message))
		s.m.logs.Event(s.id, "error", "connection", "falha de conexão", map[string]any{"reason": int(evt.Reason), "message": evt.Message})
	case *events.ClientOutdated:
		s.setStatus("failed", "versão do cliente desatualizada: atualize o whatsmeow")
		s.m.logs.Event(s.id, "error", "connection", "cliente desatualizado", nil)
	case *events.Disconnected:
		if s.getStatus() == "connected" {
			s.setStatus("reconnecting", "")
		}
	case *events.Message:
		s.onMessage(evt)
	case *events.HistorySync:
		s.onHistorySync(evt)
	case *events.Receipt:
		s.onReceipt(evt)
	case *events.Contact:
		s.onContact(evt)
	case *events.PushName:
		s.onPushName(evt)
	case *events.LabelEdit:
		_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtLabelsEdit, domain.Label{ID: evt.LabelID, Name: evt.Action.GetName(),
			Color: int(evt.Action.GetColor()), Deleted: evt.Action.GetDeleted()})
	case *events.LabelAssociationChat:
		_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtLabelsAssoc, domain.LabelAssoc{ChatJID: evt.JID.ToNonAD().String(),
			LabelID: evt.LabelID, Labeled: evt.Action.GetLabeled()})
	case *events.JoinedGroup:
		s.publishGroups([]*types.GroupInfo{&evt.GroupInfo})
	case *events.GroupInfo:
		if info, err := s.cli.GetGroupInfo(s.ctx, evt.JID); err == nil {
			s.publishGroups([]*types.GroupInfo{info})
		}
	case *events.CallOffer:
		st := s.Settings()
		rejected := false
		if st.RejectCalls {
			if err := s.cli.RejectCall(s.ctx, evt.From, evt.CallID); err == nil {
				rejected = true
				if st.RejectCallMessage != "" {
					_ = s.m.bus.EnqueueSend(s.ctx, s.id, domain.SendRequest{Type: "text", To: evt.From.ToNonAD().String(), Text: st.RejectCallMessage}, "")
				}
			}
		}
		_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtCall, map[string]any{"from": evt.From.ToNonAD().String(), "call_id": evt.CallID, "rejected": rejected})
	case *events.Archive:
		v := evt.Action.GetArchived()
		s.publishChatState(domain.ChatState{ChatJID: evt.JID.ToNonAD().String(), Archived: &v})
	case *events.Pin:
		v := evt.Action.GetPinned()
		s.publishChatState(domain.ChatState{ChatJID: evt.JID.ToNonAD().String(), Pinned: &v})
	case *events.Mute:
		v := evt.Action.GetMuted()
		st := domain.ChatState{ChatJID: evt.JID.ToNonAD().String(), Muted: &v}
		if v {
			end := evt.Action.GetMuteEndTimestamp()
			var t time.Time
			if end <= 0 {
				t = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC) // silenciado para sempre
			} else {
				t = time.UnixMilli(end).UTC()
			}
			st.MutedUntil = &t
		}
		s.publishChatState(st)
	case *events.MarkChatAsRead:
		v := evt.Action.GetRead()
		s.publishChatState(domain.ChatState{ChatJID: evt.JID.ToNonAD().String(), MarkedRead: &v})
	case *events.Picture:
		_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtPicture, domain.PictureUpdate{JID: evt.JID.ToNonAD().String(), Removed: evt.Remove, PictureID: evt.PictureID})
	case *events.OfflineSyncCompleted:
		s.m.logs.Event(s.id, "info", "sync", fmt.Sprintf("sincronização offline concluída (%d itens)", evt.Count), nil)
	}
}

func (s *Session) publishChatState(st domain.ChatState) {
	_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtChatsState, st)
}

// resyncAppState baixa de novo o app state completo: reemite arquivado, fixado,
// silenciado, etiquetas e agenda. Útil para instâncias pareadas antes desses eventos existirem.
func (s *Session) resyncAppState(ctx context.Context) error {
	for _, name := range appstate.AllPatchNames {
		if err := s.cli.FetchAppState(ctx, name, true, false); err != nil {
			s.m.logs.Event(s.id, "warn", "sync", "falha ao ressincronizar app state "+string(name)+": "+err.Error(), nil)
		}
	}
	s.m.logs.Event(s.id, "info", "sync", "app state ressincronizado (arquivadas, fixadas, silenciadas, etiquetas e agenda)", nil)
	return nil
}

// initialSync publica grupos e contatos conhecidos logo após conectar.
func (s *Session) initialSync() {
	time.Sleep(3 * time.Second)
	if groups, err := s.cli.GetJoinedGroups(s.ctx); err == nil {
		s.publishGroups(groups)
	} else {
		s.m.logs.Event(s.id, "warn", "sync", "falha ao listar grupos: "+err.Error(), nil)
	}
	if !s.Settings().IgnoreChannels {
		if nls, err := s.cli.GetSubscribedNewsletters(s.ctx); err == nil && len(nls) > 0 {
			chats := make([]domain.Chat, 0, len(nls))
			for _, n := range nls {
				chats = append(chats, domain.Chat{JID: n.ID.String(), Kind: 3, Name: n.ThreadMeta.Name.Text})
			}
			_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtChatsUpsert, chats)
		}
	}
	time.Sleep(20 * time.Second) // dá tempo do app state (agenda) chegar
	s.publishAllContacts()
	// No primeiro pareamento as chaves do app state chegam depois do sync inicial e o whatsmeow
	// pode pular os patches de arquivar/fixar. Uma ressincronização completa garante o estado.
	if s.ctx.Err() == nil {
		_ = s.resyncAppState(s.ctx)
	}
}

func (s *Session) publishAllContacts() {
	all, err := s.cli.Store.Contacts.GetAllContacts(s.ctx)
	if err != nil {
		return
	}
	batch := make([]domain.Contact, 0, 500)
	var maps []domain.LIDMapping
	for jid, info := range all {
		c := s.contactFromJID(jid)
		c.SavedName = info.FullName
		if c.SavedName == "" {
			c.SavedName = info.FirstName
		}
		c.PushName = info.PushName
		c.BusinessName = info.BusinessName
		c.PhoneMasked = info.RedactedPhone
		c.InAddressBook = info.FullName != "" || info.FirstName != ""
		if c.LID != "" && c.Phone != "" {
			maps = append(maps, domain.LIDMapping{LID: c.LID, PN: c.Phone + "@s.whatsapp.net", Source: domain.SrcAddressBook})
		}
		batch = append(batch, c)
		if len(batch) == 500 {
			_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtContactsUpsert, batch)
			batch = make([]domain.Contact, 0, 500)
		}
	}
	if len(batch) > 0 {
		_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtContactsUpsert, batch)
	}
	s.publishMappings(maps)
	s.m.logs.Event(s.id, "info", "sync", fmt.Sprintf("%d contatos sincronizados", len(all)), nil)
}

// contactFromJID preenche LID e número usando o mapeamento conhecido pelo whatsmeow.
func (s *Session) contactFromJID(jid types.JID) domain.Contact {
	jid = jid.ToNonAD()
	c := domain.Contact{}
	switch jid.Server {
	case types.HiddenUserServer:
		c.LID = jid.String()
		if pn, err := s.cli.Store.LIDs.GetPNForLID(s.ctx, jid); err == nil && !pn.IsEmpty() {
			c.Phone = pn.User
			c.JID = pn.ToNonAD().String()
		} else {
			c.JID = c.LID
		}
	default:
		c.JID = jid.String()
		if jid.Server == types.DefaultUserServer {
			c.Phone = jid.User
			if lid, err := s.cli.Store.LIDs.GetLIDForPN(s.ctx, jid); err == nil && !lid.IsEmpty() {
				c.LID = lid.ToNonAD().String()
			}
		}
	}
	return c
}

func (s *Session) publishMappings(maps []domain.LIDMapping) {
	if len(maps) == 0 {
		return
	}
	for i := 0; i < len(maps); i += 1000 {
		end := min(i+1000, len(maps))
		_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtLIDMapping, maps[i:end])
	}
}

func (s *Session) publishGroups(groups []*types.GroupInfo) {
	if len(groups) == 0 {
		return
	}
	out := make([]domain.Group, 0, len(groups))
	var maps []domain.LIDMapping
	for _, g := range groups {
		dg := domain.Group{JID: g.JID.String(), Name: g.Name, Topic: g.Topic, LIDMode: g.AddressingMode == types.AddressingModeLID}
		if !g.OwnerPN.IsEmpty() {
			dg.OwnerPN = g.OwnerPN.User
		}
		if !g.GroupCreated.IsZero() {
			t := g.GroupCreated
			dg.Created = &t
		}
		for _, p := range g.Participants {
			dp := domain.Participant{JID: p.JID.ToNonAD().String(), PhoneMasked: p.DisplayName}
			if !p.LID.IsEmpty() {
				dp.LID = p.LID.ToNonAD().String()
			}
			if !p.PhoneNumber.IsEmpty() {
				dp.Phone = p.PhoneNumber.User
			} else if p.JID.Server == types.DefaultUserServer {
				dp.Phone = p.JID.User
			}
			if dp.LID != "" && dp.Phone != "" {
				maps = append(maps, domain.LIDMapping{LID: dp.LID, PN: dp.Phone + "@s.whatsapp.net", Source: domain.SrcGroup})
			}
			if p.IsSuperAdmin {
				dp.Role = 2
			} else if p.IsAdmin {
				dp.Role = 1
			}
			dg.Participants = append(dg.Participants, dp)
		}
		out = append(out, dg)
	}
	s.publishMappings(maps)
	for i := 0; i < len(out); i += 50 {
		end := min(i+50, len(out))
		_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtGroupsUpsert, out[i:end])
	}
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
