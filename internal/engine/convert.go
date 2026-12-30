package engine

import (
	"fmt"
	"log/slog"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"

	"github.com/wosch/wosch-wa/internal/domain"
)

// ---------- logger do whatsmeow -> slog ----------

type waLogger struct{ module string }

func newWALogger(module string) waLog.Logger { return waLogger{module: module} }

func (l waLogger) Warnf(msg string, args ...any) {
	slog.Warn(fmt.Sprintf(msg, args...), "module", l.module)
}
func (l waLogger) Errorf(msg string, args ...any) {
	slog.Error(fmt.Sprintf(msg, args...), "module", l.module)
}
func (l waLogger) Infof(msg string, args ...any) {
	slog.Debug(fmt.Sprintf(msg, args...), "module", l.module)
}
func (l waLogger) Debugf(string, ...any)     {}
func (l waLogger) Sub(m string) waLog.Logger { return waLogger{module: l.module + "/" + m} }

// ---------- mensagens ----------

func (s *Session) skipChat(chat types.JID) bool {
	st := s.Settings()
	switch {
	case chat.Server == types.BroadcastServer && chat.User == "status":
		return st.IgnoreStatus
	case chat.Server == types.NewsletterServer:
		return st.IgnoreChannels
	case chat.Server == types.GroupServer:
		return st.IgnoreGroups
	}
	return false
}

func (s *Session) onMessage(evt *events.Message) {
	if s.skipChat(evt.Info.Chat) {
		return
	}
	msg, maps := s.normalize(evt, false)
	s.publishMappings(maps)
	if msg == nil {
		return
	}
	if msg.PushName != "" && !msg.FromMe {
		c := s.contactFromJID(evt.Info.Sender)
		c.PushName = msg.PushName
		_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtContactsUpsert, []domain.Contact{c})
	}
	_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtMessagesUpsert, []domain.Message{*msg})
	if s.Settings().ReadMessages && !msg.FromMe {
		_ = s.cli.MarkRead(s.ctx, []types.MessageID{evt.Info.ID}, time.Now(), evt.Info.Chat, evt.Info.Sender)
	}
}

// resolvePN devolve o número (JID @s.whatsapp.net) para um JID, se conhecido.
func (s *Session) resolvePN(j types.JID) types.JID {
	j = j.ToNonAD()
	if j.Server == types.DefaultUserServer {
		return j
	}
	if j.Server == types.HiddenUserServer {
		if pn, err := s.cli.Store.LIDs.GetPNForLID(s.ctx, j); err == nil && !pn.IsEmpty() {
			return pn.ToNonAD()
		}
	}
	return types.EmptyJID
}

func (s *Session) normalize(evt *events.Message, history bool) (*domain.Message, []domain.LIDMapping) {
	info := evt.Info
	var maps []domain.LIDMapping
	addMap := func(a, b types.JID) {
		a, b = a.ToNonAD(), b.ToNonAD()
		if a.Server == types.HiddenUserServer && b.Server == types.DefaultUserServer {
			maps = append(maps, domain.LIDMapping{LID: a.String(), PN: b.String(), Source: domain.SrcMessageAlt})
		} else if b.Server == types.HiddenUserServer && a.Server == types.DefaultUserServer {
			maps = append(maps, domain.LIDMapping{LID: b.String(), PN: a.String(), Source: domain.SrcMessageAlt})
		}
	}
	if !info.SenderAlt.IsEmpty() {
		addMap(info.Sender, info.SenderAlt)
	}
	if !info.RecipientAlt.IsEmpty() && !info.IsGroup {
		addMap(info.Chat, info.RecipientAlt)
	}

	m := &domain.Message{
		WaID:        info.ID,
		ChatJID:     info.Chat.ToNonAD().String(),
		SenderJID:   info.Sender.ToNonAD().String(),
		PushName:    info.PushName,
		FromMe:      info.IsFromMe,
		IsGroup:     info.IsGroup,
		TS:          info.Timestamp.UTC(),
		FromHistory: history,
	}
	// alternativa do chat (LID <-> número) para DMs
	if !info.IsGroup {
		alt := info.RecipientAlt
		if !info.IsFromMe {
			alt = info.SenderAlt
		}
		if alt.IsEmpty() {
			if pn := s.resolvePN(info.Chat); !pn.IsEmpty() && pn != info.Chat.ToNonAD() {
				alt = pn
			}
		}
		if !alt.IsEmpty() {
			m.ChatAlt = alt.ToNonAD().String()
		}
	}
	if !info.SenderAlt.IsEmpty() {
		m.SenderAlt = info.SenderAlt.ToNonAD().String()
	}
	if pn := s.resolvePN(info.Sender); !pn.IsEmpty() {
		m.SenderPhone = pn.User
	} else if !info.SenderAlt.IsEmpty() && info.SenderAlt.Server == types.DefaultUserServer {
		m.SenderPhone = info.SenderAlt.User
	}

	if !fillContent(m, evt.Message) {
		return nil, maps
	}
	if evt.IsEdit && m.EditOf == "" {
		m.EditOf = info.ID
	}
	if s.Settings().StoreRaw && evt.Message != nil {
		m.Raw, _ = proto.Marshal(evt.Message)
	}
	return m, maps
}

// fillContent identifica o tipo e o conteúdo. Retorna false para mensagens de protocolo sem conteúdo.
func fillContent(m *domain.Message, msg *waE2E.Message) bool {
	if msg == nil {
		return false
	}
	var ctx *waE2E.ContextInfo
	switch {
	case msg.GetConversation() != "":
		m.Type, m.Body = "text", msg.GetConversation()
	case msg.GetExtendedTextMessage() != nil:
		x := msg.GetExtendedTextMessage()
		m.Type, m.Body, ctx = "text", x.GetText(), x.GetContextInfo()
	case msg.GetImageMessage() != nil:
		x := msg.GetImageMessage()
		m.Type, m.Body, ctx = "image", x.GetCaption(), x.GetContextInfo()
		m.Media = &domain.Media{Mimetype: x.GetMimetype(), Size: x.GetFileLength(), Width: x.GetWidth(), Height: x.GetHeight(), DirectPath: x.GetDirectPath()}
	case msg.GetVideoMessage() != nil:
		x := msg.GetVideoMessage()
		m.Type, m.Body, ctx = "video", x.GetCaption(), x.GetContextInfo()
		m.Media = &domain.Media{Mimetype: x.GetMimetype(), Size: x.GetFileLength(), Seconds: x.GetSeconds(), Width: x.GetWidth(), Height: x.GetHeight(), DirectPath: x.GetDirectPath()}
	case msg.GetAudioMessage() != nil:
		x := msg.GetAudioMessage()
		m.Type, ctx = "audio", x.GetContextInfo()
		m.Media = &domain.Media{Mimetype: x.GetMimetype(), Size: x.GetFileLength(), Seconds: x.GetSeconds(), PTT: x.GetPTT(), DirectPath: x.GetDirectPath()}
	case msg.GetDocumentMessage() != nil:
		x := msg.GetDocumentMessage()
		m.Type, m.Body, ctx = "document", x.GetCaption(), x.GetContextInfo()
		m.Media = &domain.Media{Mimetype: x.GetMimetype(), Size: x.GetFileLength(), FileName: x.GetFileName(), DirectPath: x.GetDirectPath()}
	case msg.GetDocumentWithCaptionMessage().GetMessage().GetDocumentMessage() != nil:
		return fillContent(m, msg.GetDocumentWithCaptionMessage().GetMessage())
	case msg.GetStickerMessage() != nil:
		x := msg.GetStickerMessage()
		m.Type, ctx = "sticker", x.GetContextInfo()
		m.Media = &domain.Media{Mimetype: x.GetMimetype(), Size: x.GetFileLength(), DirectPath: x.GetDirectPath()}
	case msg.GetLocationMessage() != nil:
		x := msg.GetLocationMessage()
		m.Type = "location"
		m.Body = fmt.Sprintf("%f,%f %s %s", x.GetDegreesLatitude(), x.GetDegreesLongitude(), x.GetName(), x.GetAddress())
	case msg.GetLiveLocationMessage() != nil:
		x := msg.GetLiveLocationMessage()
		m.Type = "live_location"
		m.Body = fmt.Sprintf("%f,%f", x.GetDegreesLatitude(), x.GetDegreesLongitude())
	case msg.GetContactMessage() != nil:
		x := msg.GetContactMessage()
		m.Type, m.Body, ctx = "contact", x.GetDisplayName()+"\n"+x.GetVcard(), x.GetContextInfo()
	case msg.GetContactsArrayMessage() != nil:
		x := msg.GetContactsArrayMessage()
		m.Type, m.Body = "contacts", x.GetDisplayName()
	case msg.GetPollCreationMessage() != nil || msg.GetPollCreationMessageV3() != nil:
		x := msg.GetPollCreationMessage()
		if x == nil {
			x = msg.GetPollCreationMessageV3()
		}
		m.Type, m.Body = "poll", x.GetName()
		for _, o := range x.GetOptions() {
			m.Body += "\n- " + o.GetOptionName()
		}
	case msg.GetPollUpdateMessage() != nil:
		m.Type = "poll_vote"
		m.ReactionTo = msg.GetPollUpdateMessage().GetPollCreationMessageKey().GetID()
	case msg.GetReactionMessage() != nil:
		x := msg.GetReactionMessage()
		m.Type, m.Body, m.ReactionTo = "reaction", x.GetText(), x.GetKey().GetID()
	case msg.GetProtocolMessage() != nil:
		p := msg.GetProtocolMessage()
		switch p.GetType() {
		case waE2E.ProtocolMessage_REVOKE:
			m.Type, m.RevokeOf = "revoke", p.GetKey().GetID()
		case waE2E.ProtocolMessage_MESSAGE_EDIT:
			edited := &domain.Message{}
			fillContent(edited, p.GetEditedMessage())
			m.Type, m.Body, m.EditOf = "edit", edited.Body, p.GetKey().GetID()
		default:
			return false
		}
	case msg.GetEditedMessage().GetMessage() != nil:
		return fillContent(m, msg.GetEditedMessage().GetMessage())
	case msg.GetViewOnceMessage().GetMessage() != nil:
		return fillContent(m, msg.GetViewOnceMessage().GetMessage())
	case msg.GetEphemeralMessage().GetMessage() != nil:
		return fillContent(m, msg.GetEphemeralMessage().GetMessage())
	case msg.GetButtonsResponseMessage() != nil:
		m.Type, m.Body = "button_reply", msg.GetButtonsResponseMessage().GetSelectedDisplayText()
	case msg.GetListResponseMessage() != nil:
		m.Type, m.Body = "list_reply", msg.GetListResponseMessage().GetTitle()
	case msg.GetTemplateButtonReplyMessage() != nil:
		m.Type, m.Body = "button_reply", msg.GetTemplateButtonReplyMessage().GetSelectedDisplayText()
	default:
		return false
	}
	if ctx != nil && ctx.GetStanzaID() != "" {
		m.QuotedID = ctx.GetStanzaID()
	}
	if ctx != nil && len(ctx.GetMentionedJID()) > 0 {
		m.Mentions = append([]string(nil), ctx.GetMentionedJID()...)
	}
	return true
}

// MentionsFromRaw extrai as menções de uma mensagem já gravada (usado no backfill).
func MentionsFromRaw(raw []byte) []string {
	var msg waE2E.Message
	if len(raw) == 0 || proto.Unmarshal(raw, &msg) != nil {
		return nil
	}
	m := &domain.Message{}
	if !fillContent(m, &msg) {
		return nil
	}
	return m.Mentions
}

// ---------- history sync ----------

func (s *Session) onHistorySync(evt *events.HistorySync) {
	s.m.syncSem <- struct{}{}
	defer func() { <-s.m.syncSem }()

	data := evt.Data
	cutoff := time.Now().AddDate(0, 0, -s.inst.HistoryDays)
	var maps []domain.LIDMapping
	for _, mp := range data.GetPhoneNumberToLidMappings() {
		lid, err1 := types.ParseJID(mp.GetLidJID())
		pn, err2 := types.ParseJID(mp.GetPnJID())
		if err1 == nil && err2 == nil {
			maps = append(maps, domain.LIDMapping{LID: lid.ToNonAD().String(), PN: pn.ToNonAD().String(), Source: domain.SrcHistory})
		}
	}

	var contacts []domain.Contact
	for _, p := range data.GetPushnames() {
		if j, err := types.ParseJID(p.GetID()); err == nil && p.GetPushname() != "" {
			c := s.contactFromJID(j)
			c.PushName = p.GetPushname()
			contacts = append(contacts, c)
		}
	}

	chats := make([]domain.Chat, 0, len(data.GetConversations()))
	msgBatch := make([]domain.Message, 0, 300)
	total := 0
	flush := func() {
		if len(msgBatch) == 0 {
			return
		}
		_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtMessagesUpsert, msgBatch)
		msgBatch = make([]domain.Message, 0, 300)
	}

	for _, conv := range data.GetConversations() {
		chatJID, err := types.ParseJID(conv.GetID())
		if err != nil || s.skipChat(chatJID) {
			continue
		}
		ch := domain.Chat{JID: chatJID.ToNonAD().String(), Kind: chatKind(chatJID), Name: conv.GetName(),
			Unread: int(conv.GetUnreadCount()), Archived: conv.GetArchived(), Pinned: conv.GetPinned() > 0}
		if ch.Name == "" {
			ch.Name = conv.GetDisplayName()
		}
		if lid := conv.GetLidJID(); lid != "" {
			ch.LID = lid
		}
		if pn := conv.GetPnJID(); pn != "" {
			if j, err := types.ParseJID(pn); err == nil {
				ch.Phone = j.User
				if ch.LID != "" {
					maps = append(maps, domain.LIDMapping{LID: ch.LID, PN: j.ToNonAD().String(), Source: domain.SrcHistory})
				}
			}
		}
		if ts := conv.GetConversationTimestamp(); ts > 0 {
			t := time.Unix(int64(ts), 0).UTC()
			ch.LastTS = &t
		}
		if mute := conv.GetMuteEndTime(); mute > 0 {
			t := time.Unix(int64(mute), 0).UTC()
			ch.MutedUntil = &t
		}
		if ch.LastTS != nil && ch.LastTS.Before(cutoff) && len(conv.GetMessages()) == 0 {
			continue
		}
		chats = append(chats, ch)

		for _, hm := range conv.GetMessages() {
			parsed, err := s.cli.ParseWebMessage(chatJID, hm.GetMessage())
			if err != nil || parsed.Info.Timestamp.Before(cutoff) {
				continue
			}
			msg, mm := s.normalize(parsed, true)
			maps = append(maps, mm...)
			if msg == nil {
				continue
			}
			msgBatch = append(msgBatch, *msg)
			total++
			if len(msgBatch) >= 300 {
				flush()
			}
		}
	}
	// ordem: mapeamentos -> contatos -> chats -> mensagens (o ingestor resolve aliases antes)
	s.publishMappings(maps)
	for i := 0; i < len(contacts); i += 500 {
		_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtContactsUpsert, contacts[i:min(i+500, len(contacts))])
	}
	for i := 0; i < len(chats); i += 300 {
		_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtChatsUpsert, chats[i:min(i+300, len(chats))])
	}
	flush()
	_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtHistoryProgress, map[string]any{
		"sync_type": data.GetSyncType().String(), "chunk": data.GetChunkOrder(), "progress": data.GetProgress(),
		"chats": len(chats), "messages": total, "lid_mappings": len(maps)})
	s.m.logs.Event(s.id, "info", "history", fmt.Sprintf("history sync %s: %d chats, %d mensagens, %d mapeamentos LID",
		data.GetSyncType().String(), len(chats), total, len(maps)), map[string]any{"progress": data.GetProgress()})
}

func chatKind(j types.JID) int {
	switch j.Server {
	case types.GroupServer:
		return 2
	case types.NewsletterServer:
		return 3
	case types.BroadcastServer:
		return 4
	}
	return 1
}

// ---------- recibos, contatos ----------

func (s *Session) onReceipt(evt *events.Receipt) {
	status := 0
	switch evt.Type {
	case types.ReceiptTypeDelivered:
		status = 2
	case types.ReceiptTypeRead:
		status = 3
	case types.ReceiptTypePlayed:
		status = 4
	default:
		return
	}
	if evt.IsFromMe {
		return // recibo que nós mesmos enviamos de outro aparelho
	}
	_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtMessagesStatus, domain.MessageStatus{
		ChatJID: evt.Chat.ToNonAD().String(), IDs: evt.MessageIDs, Status: status, TS: evt.Timestamp.UTC()})
}

func (s *Session) onContact(evt *events.Contact) {
	c := s.contactFromJID(evt.JID)
	var maps []domain.LIDMapping
	if a := evt.Action; a != nil {
		c.SavedName = a.GetFullName()
		if c.SavedName == "" {
			c.SavedName = a.GetFirstName()
		}
		c.Username = a.GetUsername()
		c.InAddressBook = true
		c.Source = domain.SrcAddressBook
		if a.GetLidJID() != "" {
			c.LID = a.GetLidJID()
		}
		if pn := a.GetPnJID(); pn != "" {
			if j, err := types.ParseJID(pn); err == nil {
				c.Phone = j.User
				c.JID = j.ToNonAD().String()
				if c.LID != "" {
					maps = append(maps, domain.LIDMapping{LID: c.LID, PN: c.JID, Source: domain.SrcAddressBook})
				}
			}
		}
	}
	s.publishMappings(maps)
	_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtContactsUpsert, []domain.Contact{c})
}

func (s *Session) onPushName(evt *events.PushName) {
	c := s.contactFromJID(evt.JID)
	c.PushName = evt.NewPushName
	if !evt.JIDAlt.IsEmpty() {
		alt := evt.JIDAlt.ToNonAD()
		if alt.Server == types.DefaultUserServer {
			c.Phone = alt.User
			c.JID = alt.String()
		} else if alt.Server == types.HiddenUserServer {
			c.LID = alt.String()
		}
		if c.LID != "" && c.Phone != "" {
			s.publishMappings([]domain.LIDMapping{{LID: c.LID, PN: c.Phone + "@s.whatsapp.net", Source: domain.SrcMessageAlt}})
		}
	}
	_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtContactsUpsert, []domain.Contact{c})
}
