package engine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"github.com/wosch/wosch-wa/internal/bus"
	"github.com/wosch/wosch-wa/internal/domain"
)

// handleCommand despacha cada comando numa goroutine: um comando lento (ex.: foto de perfil)
// não pode travar os outros. cmdSem limita o total; fotos têm fila própria (picSem).
func (s *Session) handleCommand(msg *nats.Msg) {
	go func() {
		s.cmdSem <- struct{}{}
		defer func() { <-s.cmdSem }()
		s.runCommandMsg(msg)
	}()
}

func (s *Session) runCommandMsg(msg *nats.Msg) {
	parts := strings.SplitN(msg.Subject, ".", 3)
	if len(parts) < 3 {
		return
	}
	var cmd domain.Command
	_ = json.Unmarshal(msg.Data, &cmd)
	action := parts[2]
	ctx, cancel := context.WithTimeout(s.ctx, 60*time.Second)
	defer cancel()
	data, code, err := s.runCommand(ctx, action, cmd.Data)
	if err != nil {
		if code == 0 {
			code = 400
		}
		bus.Fail(msg, code, err)
		return
	}
	bus.OK(msg, data)
}

func (s *Session) requireLogin() error {
	if !s.cli.IsLoggedIn() {
		return errors.New("instância não está conectada ao WhatsApp")
	}
	return nil
}

func (s *Session) runCommand(ctx context.Context, action string, raw json.RawMessage) (any, int, error) {
	switch action {
	case "status":
		out := map[string]any{"status": s.getStatus(), "logged_in": s.cli.IsLoggedIn(), "connected": s.cli.IsConnected(), "worker": s.m.cfg.WorkerID}
		if s.cli.Store.ID != nil {
			out["jid"] = s.cli.Store.ID.ToNonAD().String()
			out["lid"] = s.cli.Store.GetLID().ToNonAD().String()
			out["push_name"] = s.cli.Store.PushName
			out["platform"] = s.cli.Store.Platform
		}
		return out, 0, nil
	case "qr", "pair":
		if s.cli.IsLoggedIn() {
			return nil, 409, errors.New("instância já está conectada")
		}
		qr := s.QR()
		return map[string]any{"status": s.getStatus(), "qr": qr.Code, "qr_png_base64": qr.PNG, "pair_code": qr.PairCode, "expires_in": qr.ExpiresSec}, 0, nil
	case "logout":
		if s.cli.IsLoggedIn() {
			_ = s.cli.Logout(ctx)
		}
		_, _ = s.m.pool.Exec(ctx, `UPDATE instances SET wa_jid=NULL, wa_device=NULL, status='logged_out', status_reason='logout pela API' WHERE id=$1`, s.id)
		s.setStatus("logged_out", "logout pela API")
		s.shutdown(false)
		return map[string]any{"status": "logged_out"}, 0, nil
	case "disconnect":
		s.setStatus("disconnected", "desligada pelo painel/API")
		s.shutdown(false)
		return map[string]any{"status": "disconnected"}, 0, nil
	case "restart":
		s.cli.Disconnect()
		time.Sleep(500 * time.Millisecond)
		if err := s.connect(); err != nil {
			return nil, 500, err
		}
		return map[string]any{"status": "connecting"}, 0, nil
	case "settings.reload":
		inst, err := s.m.loadInstance(ctx, s.id)
		if err != nil {
			return nil, 500, err
		}
		s.mu.Lock()
		s.settings = inst.Settings
		s.inst.HistoryDays = inst.HistoryDays
		s.mu.Unlock()
		s.applyRate()
		if inst.Settings.AlwaysOnline && s.cli.IsConnected() {
			_ = s.cli.SendPresence(ctx, types.PresenceAvailable)
		} else if s.cli.IsConnected() {
			_ = s.cli.SendPresence(ctx, types.PresenceUnavailable)
		}
		return map[string]any{"reloaded": true}, 0, nil
	}

	if err := s.requireLogin(); err != nil {
		return nil, 409, err
	}
	switch action {
	case "check_numbers":
		var req struct {
			Phones []string `json:"phones"`
		}
		_ = json.Unmarshal(raw, &req)
		if len(req.Phones) == 0 || len(req.Phones) > 500 {
			return nil, 400, errors.New("envie entre 1 e 500 números")
		}
		q := make([]string, 0, len(req.Phones))
		for _, p := range req.Phones {
			q = append(q, "+"+normalizePhone(onlyDigits(p)))
		}
		res, err := s.cli.IsOnWhatsApp(ctx, q)
		if err != nil {
			return nil, 502, err
		}
		var jids []types.JID
		for _, r := range res {
			if r.IsIn {
				jids = append(jids, r.JID)
			}
		}
		infos := map[types.JID]types.UserInfo{}
		if len(jids) > 0 {
			infos, _ = s.cli.GetUserInfo(ctx, jids)
		}
		out := make([]map[string]any, 0, len(res))
		var maps []domain.LIDMapping
		for _, r := range res {
			item := map[string]any{"query": r.Query, "exists": r.IsIn}
			if r.IsIn {
				item["jid"] = r.JID.ToNonAD().String()
				item["phone"] = r.JID.User
				if inf, ok := infos[r.JID]; ok && !inf.LID.IsEmpty() {
					item["lid"] = inf.LID.ToNonAD().String()
					maps = append(maps, domain.LIDMapping{LID: inf.LID.ToNonAD().String(), PN: r.JID.ToNonAD().String(), Source: domain.SrcLookup})
				}
				item["is_business"] = r.VerifiedName != nil
			}
			out = append(out, item)
		}
		s.publishMappings(maps)
		return out, 0, nil
	case "profile_picture":
		var req struct {
			JID     string `json:"jid"`
			Preview bool   `json:"preview"`
		}
		_ = json.Unmarshal(raw, &req)
		j, err := ParseTo(req.JID)
		if err != nil {
			return nil, 400, err
		}
		select {
		case s.picSem <- struct{}{}:
			defer func() { <-s.picSem }()
		case <-time.After(10 * time.Second):
			return nil, 429, errors.New("fila de fotos cheia, tente em instantes")
		}
		wctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		if err := s.picLimit.Wait(wctx); err != nil {
			return nil, 429, errors.New("muitas consultas de foto, tente em instantes")
		}
		if j.Server == types.NewsletterServer {
			// canais: a foto vem nos metadados do canal
			info, err := s.cli.GetNewsletterInfo(wctx, j)
			if err != nil || info == nil {
				reason := "sem metadados"
				if err != nil {
					reason = err.Error()
				}
				return map[string]any{"url": nil, "reason": reason}, 0, nil
			}
			// canais às vezes trazem só o direct_path: a imagem fica em mmg.whatsapp.net
			picURL := func(p *types.ProfilePictureInfo) string {
				if p == nil {
					return ""
				}
				if p.URL != "" {
					return p.URL
				}
				if p.DirectPath != "" {
					return "https://mmg.whatsapp.net" + p.DirectPath
				}
				return ""
			}
			u, id := picURL(&info.ThreadMeta.Preview), info.ThreadMeta.Preview.ID
			if full := picURL(info.ThreadMeta.Picture); (!req.Preview || u == "") && full != "" {
				u, id = full, info.ThreadMeta.Picture.ID
			}
			name := info.ThreadMeta.Name.Text
			if u == "" {
				return map[string]any{"url": nil, "name": name}, 0, nil
			}
			return map[string]any{"url": u, "id": id, "name": name}, 0, nil
		}
		pic, err := s.cli.GetProfilePictureInfo(wctx, j, &whatsmeow.GetProfilePictureParams{Preview: req.Preview})
		if err != nil {
			msg := err.Error()
			if strings.Contains(msg, "rate-overlimit") || strings.Contains(msg, "429") || errors.Is(err, context.DeadlineExceeded) {
				return nil, 429, err
			}
			// sem permissão (privacidade) ou sem foto: resposta "sem foto"
			return map[string]any{"url": nil, "reason": msg}, 0, nil
		}
		if pic == nil {
			return map[string]any{"url": nil}, 0, nil
		}
		return map[string]any{"url": pic.URL, "id": pic.ID}, 0, nil
	case "newsletter.messages":
		var req struct {
			JID   string `json:"jid"`
			Count int    `json:"count"`
		}
		_ = json.Unmarshal(raw, &req)
		j, err := types.ParseJID(req.JID)
		if err != nil || j.Server != types.NewsletterServer {
			return nil, 400, errors.New("jid do canal inválido (formato ...@newsletter)")
		}
		if req.Count <= 0 || req.Count > 100 {
			req.Count = 50
		}
		posts, err := s.cli.GetNewsletterMessages(ctx, j, &whatsmeow.GetNewsletterMessagesParams{Count: req.Count})
		if err != nil {
			return nil, 502, err
		}
		msgs := make([]domain.Message, 0, len(posts))
		for _, p := range posts {
			m := domain.Message{WaID: p.MessageID, ChatJID: j.String(), SenderJID: j.String(), TS: p.Timestamp.UTC(), FromHistory: true}
			if p.MessageID == "" {
				m.WaID = strconv.Itoa(int(p.MessageServerID))
			}
			if !fillContent(&m, p.Message) {
				continue
			}
			if s.Settings().StoreRaw && p.Message != nil {
				m.Raw, _ = proto.Marshal(p.Message)
			}
			msgs = append(msgs, m)
		}
		if len(msgs) > 0 {
			_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtMessagesUpsert, msgs)
		}
		return map[string]any{"fetched": len(msgs)}, 0, nil
	case "sync.appstate":
		go func() {
			bctx, cancel := context.WithTimeout(s.ctx, 5*time.Minute)
			defer cancel()
			_ = s.resyncAppState(bctx)
		}()
		return map[string]any{"started": true}, 0, nil
	case "presence":
		var req struct {
			To    string `json:"to"`
			State string `json:"state"`
		}
		_ = json.Unmarshal(raw, &req)
		if req.To == "" {
			p := types.PresenceAvailable
			if req.State == "unavailable" {
				p = types.PresenceUnavailable
			}
			return map[string]any{"ok": true}, 0, s.cli.SendPresence(ctx, p)
		}
		j, err := ParseTo(req.To)
		if err != nil {
			return nil, 400, err
		}
		state, media := types.ChatPresenceComposing, types.ChatPresenceMediaText
		switch req.State {
		case "paused":
			state = types.ChatPresencePaused
		case "recording":
			media = types.ChatPresenceMediaAudio
		}
		return map[string]any{"ok": true}, 0, s.cli.SendChatPresence(ctx, j, state, media)
	case "read":
		var req struct {
			Chat   string   `json:"chat"`
			IDs    []string `json:"ids"`
			Sender string   `json:"sender"`
		}
		_ = json.Unmarshal(raw, &req)
		chat, err := ParseTo(req.Chat)
		if err != nil || len(req.IDs) == 0 {
			return nil, 400, errors.New("chat e ids são obrigatórios")
		}
		sender := chat
		if req.Sender != "" {
			sender, _ = ParseTo(req.Sender)
		}
		return map[string]any{"ok": true}, 0, s.cli.MarkRead(ctx, req.IDs, time.Now(), chat, sender)
	case "download":
		var req struct {
			Raw []byte `json:"raw"`
		}
		_ = json.Unmarshal(raw, &req)
		var m waE2E.Message
		if err := proto.Unmarshal(req.Raw, &m); err != nil {
			return nil, 400, errors.New("mensagem sem dados de mídia")
		}
		data, err := s.cli.DownloadAny(ctx, &m)
		if err != nil {
			return nil, 410, fmt.Errorf("mídia indisponível no servidor do WhatsApp: %w", err)
		}
		if len(data) > 6<<20 {
			return nil, 413, errors.New("mídia maior que 6 MB: download direto ainda não suportado nesta versão")
		}
		return map[string]any{"base64": base64.StdEncoding.EncodeToString(data)}, 0, nil
	case "sync.contacts":
		go s.publishAllContacts()
		return map[string]any{"started": true}, 0, nil
	case "sync.groups", "groups.list":
		groups, err := s.cli.GetJoinedGroups(ctx)
		if err != nil {
			return nil, 502, err
		}
		s.publishGroups(groups)
		out := make([]map[string]any, 0, len(groups))
		for _, g := range groups {
			out = append(out, map[string]any{"jid": g.JID.String(), "name": g.Name, "participants": len(g.Participants), "lid_addressing": g.AddressingMode == types.AddressingModeLID})
		}
		return out, 0, nil
	case "sync.history":
		var req struct {
			ChatJID string `json:"chat_jid"`
			WaID    string `json:"oldest_id"`
			FromMe  bool   `json:"oldest_from_me"`
			TS      int64  `json:"oldest_ts"`
			Count   int    `json:"count"`
		}
		_ = json.Unmarshal(raw, &req)
		chat, err := ParseTo(req.ChatJID)
		if err != nil {
			return nil, 400, err
		}
		if req.Count <= 0 || req.Count > 500 {
			req.Count = 50
		}
		info := &types.MessageInfo{MessageSource: types.MessageSource{Chat: chat, IsFromMe: req.FromMe, IsGroup: chat.Server == types.GroupServer},
			ID: req.WaID, Timestamp: time.Unix(req.TS, 0)}
		hreq := s.cli.BuildHistorySyncRequest(info, req.Count)
		if _, err := s.cli.SendMessage(ctx, s.cli.Store.ID.ToNonAD(), hreq, whatsmeow.SendRequestExtra{Peer: true}); err != nil {
			return nil, 502, err
		}
		return map[string]any{"requested": true, "note": "as mensagens chegam pelo evento history.progress (ON_DEMAND)"}, 0, nil
	}
	return s.groupCommand(ctx, action, raw)
}

func (s *Session) groupCommand(ctx context.Context, action string, raw json.RawMessage) (any, int, error) {
	var req struct {
		JID          string   `json:"jid"`
		Name         string   `json:"name"`
		Topic        string   `json:"topic"`
		Participants []string `json:"participants"`
		Action       string   `json:"action"`
		Reset        bool     `json:"reset"`
	}
	_ = json.Unmarshal(raw, &req)
	parseList := func() ([]types.JID, error) {
		out := make([]types.JID, 0, len(req.Participants))
		for _, p := range req.Participants {
			j, err := ParseTo(p)
			if err != nil {
				return nil, fmt.Errorf("participante inválido %s", p)
			}
			out = append(out, j)
		}
		return out, nil
	}
	if action == "groups.create" {
		ps, err := parseList()
		if err != nil {
			return nil, 400, err
		}
		if req.Name == "" {
			return nil, 400, errors.New("name é obrigatório")
		}
		info, err := s.cli.CreateGroup(ctx, whatsmeow.ReqCreateGroup{Name: req.Name, Participants: ps})
		if err != nil {
			return nil, 502, err
		}
		s.publishGroups([]*types.GroupInfo{info})
		return map[string]any{"jid": info.JID.String(), "name": info.Name}, 0, nil
	}
	gjid, err := types.ParseJID(req.JID)
	if err != nil || gjid.Server != types.GroupServer {
		return nil, 400, errors.New("jid do grupo inválido (formato 1203...@g.us)")
	}
	switch action {
	case "groups.info":
		info, err := s.cli.GetGroupInfo(ctx, gjid)
		if err != nil {
			return nil, 404, err
		}
		s.publishGroups([]*types.GroupInfo{info})
		ps := make([]map[string]any, 0, len(info.Participants))
		for _, p := range info.Participants {
			item := map[string]any{"jid": p.JID.ToNonAD().String(), "is_admin": p.IsAdmin, "is_super_admin": p.IsSuperAdmin}
			if !p.LID.IsEmpty() {
				item["lid"] = p.LID.ToNonAD().String()
			}
			if !p.PhoneNumber.IsEmpty() {
				item["phone"] = p.PhoneNumber.User
			} else if p.JID.Server == types.DefaultUserServer {
				item["phone"] = p.JID.User
			}
			if p.DisplayName != "" {
				item["phone_masked"] = p.DisplayName
			}
			ps = append(ps, item)
		}
		return map[string]any{"jid": info.JID.String(), "name": info.Name, "topic": info.Topic, "created_at": info.GroupCreated,
			"announce": info.IsAnnounce, "locked": info.IsLocked, "lid_addressing": info.AddressingMode == types.AddressingModeLID, "participants": ps}, 0, nil
	case "groups.participants":
		ps, err := parseList()
		if err != nil || len(ps) == 0 {
			return nil, 400, errors.New("participants é obrigatório")
		}
		act := whatsmeow.ParticipantChange(req.Action)
		switch act {
		case whatsmeow.ParticipantChangeAdd, whatsmeow.ParticipantChangeRemove, whatsmeow.ParticipantChangePromote, whatsmeow.ParticipantChangeDemote:
		default:
			return nil, 400, errors.New("action deve ser add, remove, promote ou demote")
		}
		res, err := s.cli.UpdateGroupParticipants(ctx, gjid, ps, act)
		if err != nil {
			return nil, 502, err
		}
		out := make([]map[string]any, 0, len(res))
		for _, p := range res {
			out = append(out, map[string]any{"jid": p.JID.ToNonAD().String(), "error": p.Error})
		}
		return out, 0, nil
	case "groups.invite":
		link, err := s.cli.GetGroupInviteLink(ctx, gjid, req.Reset)
		if err != nil {
			return nil, 502, err
		}
		return map[string]any{"invite_link": link}, 0, nil
	case "groups.leave":
		return map[string]any{"left": true}, 0, s.cli.LeaveGroup(ctx, gjid)
	case "groups.update":
		if req.Name != "" {
			if err := s.cli.SetGroupName(ctx, gjid, req.Name); err != nil {
				return nil, 502, err
			}
		}
		if req.Topic != "" {
			if err := s.cli.SetGroupTopic(ctx, gjid, "", "", req.Topic); err != nil {
				return nil, 502, err
			}
		}
		return map[string]any{"updated": true}, 0, nil
	}
	return nil, 404, fmt.Errorf("comando desconhecido: %s", action)
}
