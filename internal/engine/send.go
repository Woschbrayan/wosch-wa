package engine

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"github.com/wosch/wosch-wa/internal/domain"
)

const maxMediaBytes = 64 << 20

// ParseTo aceita número (5541999999999), JID completo (...@s.whatsapp.net, ...@lid, ...@g.us).
func ParseTo(to string) (types.JID, error) {
	to = strings.TrimSpace(to)
	if to == "" {
		return types.EmptyJID, errors.New("destinatário vazio")
	}
	if strings.Contains(to, "@") {
		j, err := types.ParseJID(to)
		if err != nil {
			return types.EmptyJID, err
		}
		return j.ToNonAD(), nil
	}
	if strings.Contains(to, "-") { // grupo antigo 5541...-1600000000
		return types.NewJID(to, types.GroupServer), nil
	}
	d := onlyDigits(to)
	if len(d) < 8 {
		return types.EmptyJID, errors.New("número inválido")
	}
	if len(d) >= 18 {
		return types.NewJID(d, types.GroupServer), nil
	}
	return types.NewJID(d, types.DefaultUserServer), nil
}

func (s *Session) processSend(msg jetstream.Msg) {
	var req domain.SendRequest
	if err := json.Unmarshal(msg.Data(), &req); err != nil {
		_ = msg.Term()
		return
	}
	replyTo := msg.Headers().Get("Wosch-Reply")
	if !s.cli.IsLoggedIn() {
		s.finishSend(req, replyTo, "", errors.New("instância não está conectada"))
		_ = msg.Term()
		return
	}
	if !s.cli.IsConnected() {
		_ = msg.NakWithDelay(5 * time.Second)
		return
	}
	st := s.Settings()

	// limite diário
	today := time.Now().Format("2006-01-02")
	if s.dayKey != today {
		s.dayKey, s.dayCount = today, 0
	}
	if st.DailyLimit > 0 && s.dayCount >= st.DailyLimit {
		s.finishSend(req, replyTo, "", fmt.Errorf("limite diário de %d envios atingido", st.DailyLimit))
		_ = msg.Term()
		return
	}

	to, err := s.resolveRecipient(s.ctx, req.To)
	if err != nil {
		s.finishSend(req, replyTo, "", err)
		_ = msg.Term()
		return
	}

	// anti-ban: ritmo por minuto + atraso aleatório + simulação de digitação
	if !req.NoDelay {
		_ = s.limiter.Wait(s.ctx)
		delay := jitter(st.JitterMinMs, st.JitterMaxMs)
		if st.TypingSimulation && to.Server != types.GroupServer && (req.Type == "text" || req.Type == "audio") {
			media := types.ChatPresenceMediaText
			if req.Type == "audio" {
				media = types.ChatPresenceMediaAudio
			}
			_ = s.cli.SendChatPresence(s.ctx, to, types.ChatPresenceComposing, media)
			time.Sleep(delay)
			_ = s.cli.SendChatPresence(s.ctx, to, types.ChatPresencePaused, media)
		} else {
			time.Sleep(delay)
		}
	}
	_ = msg.InProgress()

	ctx, cancel := context.WithTimeout(s.ctx, 2*time.Minute)
	defer cancel()
	waMsg, err := s.buildMessage(ctx, to, req)
	if err != nil {
		s.finishSend(req, replyTo, "", err)
		_ = msg.Term()
		return
	}
	resp, err := s.cli.SendMessage(ctx, to, waMsg)
	if err != nil {
		if md := msg.Headers(); md != nil {
			if meta, e := msg.Metadata(); e == nil && meta.NumDelivered < 3 {
				_ = msg.NakWithDelay(10 * time.Second)
				return
			}
		}
		s.finishSend(req, replyTo, "", err)
		_ = msg.Term()
		return
	}
	s.dayCount++
	_ = msg.Ack()

	// o WhatsApp não devolve nossas próprias mensagens: publicamos para o ingestor gravar
	out := &domain.Message{WaID: resp.ID, ChatJID: to.String(), FromMe: true, IsGroup: to.Server == types.GroupServer, TS: resp.Timestamp.UTC()}
	if s.cli.Store.ID != nil {
		out.SenderJID = s.cli.Store.ID.ToNonAD().String()
		out.SenderPhone = s.cli.Store.ID.User
	}
	if to.Server == types.HiddenUserServer {
		if pn := s.resolvePN(to); !pn.IsEmpty() {
			out.ChatAlt = pn.String()
		}
	} else if to.Server == types.DefaultUserServer {
		if lid, err := s.cli.Store.LIDs.GetLIDForPN(ctx, to); err == nil && !lid.IsEmpty() {
			out.ChatAlt = lid.ToNonAD().String()
		}
	}
	if fillContent(out, waMsg) {
		if st.StoreRaw {
			out.Raw, _ = proto.Marshal(waMsg)
		}
		_ = s.m.bus.PublishEvent(s.ctx, s.id, domain.EvtMessagesUpsert, []domain.Message{*out})
	}
	s.finishSend(req, replyTo, resp.ID, nil)
}

func (s *Session) finishSend(req domain.SendRequest, replyTo, waID string, err error) {
	res := domain.SendResult{JobID: req.JobID, To: req.To, TS: time.Now().UTC(), ID: waID, Status: "sent"}
	if err != nil {
		res.Status, res.Error = "failed", err.Error()
		s.m.logs.Event(s.id, "warn", "send", "falha no envio: "+err.Error(), map[string]any{"to": req.To, "type": req.Type, "job_id": req.JobID})
	}
	if req.JobID > 0 {
		_, _ = s.m.pool.Exec(context.Background(), `UPDATE send_jobs SET status=$2, wa_id=NULLIF($3,''), error=NULLIF($4,''), sent_at=now() WHERE id=$1`,
			req.JobID, res.Status, waID, res.Error)
	}
	if replyTo != "" {
		raw, _ := json.Marshal(res)
		_ = s.m.bus.NC.Publish(replyTo, raw)
	}
}

func jitter(minMs, maxMs int) time.Duration {
	if maxMs <= 0 {
		return 0
	}
	if minMs > maxMs {
		minMs = maxMs
	}
	return time.Duration(minMs+rand.IntN(maxMs-minMs+1)) * time.Millisecond
}

// quotedInfo busca no banco quem enviou a mensagem citada (necessário para responder corretamente).
func (s *Session) quotedInfo(ctx context.Context, chat types.JID, id string) *waE2E.ContextInfo {
	if id == "" {
		return nil
	}
	ci := &waE2E.ContextInfo{StanzaID: proto.String(id), QuotedMessage: &waE2E.Message{Conversation: proto.String("")}}
	var sender *string
	var fromMe bool
	var body *string
	err := s.m.pool.QueryRow(ctx, `SELECT sender_jid, from_me, body FROM messages WHERE instance_id=$1 AND wa_id=$2 ORDER BY ts DESC LIMIT 1`, s.id, id).Scan(&sender, &fromMe, &body)
	if err == nil {
		if body != nil {
			ci.QuotedMessage = &waE2E.Message{Conversation: body}
		}
		if fromMe && s.cli.Store.ID != nil {
			ci.Participant = proto.String(s.cli.Store.ID.ToNonAD().String())
		} else if sender != nil {
			ci.Participant = sender
		}
	} else {
		ci.Participant = proto.String(chat.String())
	}
	return ci
}

func (s *Session) withContext(ctx context.Context, to types.JID, req domain.SendRequest) *waE2E.ContextInfo {
	ci := s.quotedInfo(ctx, to, req.QuotedID)
	if len(req.Mentions) > 0 {
		if ci == nil {
			ci = &waE2E.ContextInfo{}
		}
		for _, mnt := range req.Mentions {
			if j, err := ParseTo(mnt); err == nil {
				ci.MentionedJID = append(ci.MentionedJID, j.String())
			}
		}
	}
	return ci
}

func (s *Session) buildMessage(ctx context.Context, to types.JID, req domain.SendRequest) (*waE2E.Message, error) {
	switch req.Type {
	case "text":
		if req.Text == "" {
			return nil, errors.New("text é obrigatório")
		}
		ci := s.withContext(ctx, to, req)
		if ci == nil {
			return &waE2E.Message{Conversation: proto.String(req.Text)}, nil
		}
		return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(req.Text), ContextInfo: ci}}, nil
	case "image", "video", "audio", "document", "sticker":
		return s.buildMedia(ctx, to, req)
	case "location":
		l := req.Location
		if l == nil {
			return nil, errors.New("location é obrigatório")
		}
		return &waE2E.Message{LocationMessage: &waE2E.LocationMessage{DegreesLatitude: proto.Float64(l.Latitude),
			DegreesLongitude: proto.Float64(l.Longitude), Name: proto.String(l.Name), Address: proto.String(l.Address)}}, nil
	case "contact":
		c := req.Contact
		if c == nil {
			return nil, errors.New("contact é obrigatório")
		}
		d := onlyDigits(c.Phone)
		vcard := fmt.Sprintf("BEGIN:VCARD\nVERSION:3.0\nFN:%s\nTEL;type=CELL;type=VOICE;waid=%s:+%s\nEND:VCARD", c.Name, d, d)
		return &waE2E.Message{ContactMessage: &waE2E.ContactMessage{DisplayName: proto.String(c.Name), Vcard: proto.String(vcard)}}, nil
	case "poll":
		p := req.Poll
		if p == nil || len(p.Options) < 2 {
			return nil, errors.New("poll precisa de question e pelo menos 2 options")
		}
		sel := p.Selectable
		if sel <= 0 {
			sel = 1
		}
		return s.cli.BuildPollCreation(p.Question, p.Options, sel), nil
	case "reaction":
		sender, err := s.targetSender(ctx, to, req)
		if err != nil {
			return nil, err
		}
		return s.cli.BuildReaction(to, sender, req.TargetID, req.Emoji), nil
	case "edit":
		if req.TargetID == "" || req.Text == "" {
			return nil, errors.New("target_id e text são obrigatórios")
		}
		return s.cli.BuildEdit(to, req.TargetID, &waE2E.Message{Conversation: proto.String(req.Text)}), nil
	case "revoke":
		if req.TargetID == "" {
			return nil, errors.New("target_id é obrigatório")
		}
		sender := types.EmptyJID
		if req.FromMe != nil && !*req.FromMe {
			sj, err := s.targetSender(ctx, to, req)
			if err != nil {
				return nil, err
			}
			sender = sj
		}
		return s.cli.BuildRevoke(to, sender, req.TargetID), nil
	}
	return nil, fmt.Errorf("tipo de mensagem não suportado: %s", req.Type)
}

func (s *Session) targetSender(ctx context.Context, chat types.JID, req domain.SendRequest) (types.JID, error) {
	if req.TargetID == "" {
		return types.EmptyJID, errors.New("target_id é obrigatório")
	}
	var sender *string
	var fromMe bool
	err := s.m.pool.QueryRow(ctx, `SELECT sender_jid, from_me FROM messages WHERE instance_id=$1 AND wa_id=$2 ORDER BY ts DESC LIMIT 1`, s.id, req.TargetID).Scan(&sender, &fromMe)
	if req.FromMe != nil {
		fromMe = *req.FromMe
	}
	if fromMe && s.cli.Store.ID != nil {
		return s.cli.Store.ID.ToNonAD(), nil
	}
	if err == nil && sender != nil {
		if j, e := types.ParseJID(*sender); e == nil {
			return j, nil
		}
	}
	return chat, nil
}

func loadMedia(ctx context.Context, m *domain.SendMedia) ([]byte, string, error) {
	if m == nil {
		return nil, "", errors.New("media é obrigatório")
	}
	var data []byte
	mime := m.Mimetype
	switch {
	case m.Base64 != "":
		b64 := m.Base64
		if i := strings.Index(b64, ","); strings.HasPrefix(b64, "data:") && i > 0 {
			if mime == "" {
				mime = strings.TrimSuffix(strings.TrimPrefix(b64[:i], "data:"), ";base64")
			}
			b64 = b64[i+1:]
		}
		d, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, "", fmt.Errorf("base64 inválido: %w", err)
		}
		data = d
	case m.URL != "":
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, m.URL, nil)
		resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
		if err != nil {
			return nil, "", fmt.Errorf("falha ao baixar mídia: %w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			return nil, "", fmt.Errorf("falha ao baixar mídia: HTTP %d", resp.StatusCode)
		}
		data, err = io.ReadAll(io.LimitReader(resp.Body, maxMediaBytes+1))
		if err != nil {
			return nil, "", err
		}
		if mime == "" {
			mime = strings.Split(resp.Header.Get("Content-Type"), ";")[0]
		}
	default:
		return nil, "", errors.New("informe media.url ou media.base64")
	}
	if len(data) > maxMediaBytes {
		return nil, "", errors.New("mídia maior que 64 MB")
	}
	if mime == "" || mime == "application/octet-stream" {
		mime = http.DetectContentType(data)
	}
	return data, mime, nil
}

// toOpus converte áudio para ogg/opus (formato do áudio "gravado" do WhatsApp) se o ffmpeg existir.
func toOpus(ctx context.Context, data []byte) ([]byte, bool) {
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		return data, false
	}
	in, _ := os.CreateTemp("", "wosch-in-*")
	defer os.Remove(in.Name())
	_, _ = in.Write(data)
	_ = in.Close()
	outName := in.Name() + ".ogg"
	defer os.Remove(outName)
	cmd := exec.CommandContext(ctx, path, "-y", "-i", in.Name(), "-vn", "-c:a", "libopus", "-b:a", "48k", "-ac", "1", "-ar", "48000", outName)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return data, false
	}
	out, err := os.ReadFile(outName)
	if err != nil {
		return data, false
	}
	return out, true
}

func (s *Session) buildMedia(ctx context.Context, to types.JID, req domain.SendRequest) (*waE2E.Message, error) {
	data, mime, err := loadMedia(ctx, req.Media)
	if err != nil {
		return nil, err
	}
	ci := s.withContext(ctx, to, req)
	var mt whatsmeow.MediaType
	switch req.Type {
	case "image":
		mt = whatsmeow.MediaImage
	case "video":
		mt = whatsmeow.MediaVideo
	case "audio":
		mt = whatsmeow.MediaAudio
		if req.Media.PTT && !strings.Contains(mime, "ogg") {
			if conv, ok := toOpus(ctx, data); ok {
				data, mime = conv, "audio/ogg; codecs=opus"
			}
		}
		if strings.Contains(mime, "ogg") {
			mime = "audio/ogg; codecs=opus"
		}
	case "document":
		mt = whatsmeow.MediaDocument
	case "sticker":
		mt = whatsmeow.MediaImage
	}
	up, err := s.cli.Upload(ctx, data, mt)
	if err != nil {
		return nil, fmt.Errorf("upload da mídia falhou: %w", err)
	}
	size := uint64(len(data))
	caption := proto.String(req.Media.Caption)
	switch req.Type {
	case "image":
		return &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: caption, Mimetype: proto.String(mime), URL: &up.URL, DirectPath: &up.DirectPath,
			MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: &size, ContextInfo: ci}}, nil
	case "video":
		return &waE2E.Message{VideoMessage: &waE2E.VideoMessage{Caption: caption, Mimetype: proto.String(mime), URL: &up.URL, DirectPath: &up.DirectPath,
			MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: &size, ContextInfo: ci}}, nil
	case "audio":
		return &waE2E.Message{AudioMessage: &waE2E.AudioMessage{Mimetype: proto.String(mime), URL: &up.URL, DirectPath: &up.DirectPath, PTT: proto.Bool(req.Media.PTT),
			MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: &size, ContextInfo: ci}}, nil
	case "document":
		name := req.Media.FileName
		if name == "" {
			name = "arquivo"
		}
		return &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{Caption: caption, Mimetype: proto.String(mime), FileName: &name, Title: &name,
			URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: &size, ContextInfo: ci}}, nil
	default: // sticker
		return &waE2E.Message{StickerMessage: &waE2E.StickerMessage{Mimetype: proto.String("image/webp"), URL: &up.URL, DirectPath: &up.DirectPath,
			MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: &size, ContextInfo: ci}}, nil
	}
}

// normalizePhone completa o DDI 55 quando o número veio só com DDD (10 ou 11 dígitos).
func normalizePhone(d string) string {
	if (len(d) == 10 || len(d) == 11) && !strings.HasPrefix(d, "55") {
		return "55" + d
	}
	if len(d) == 11 && strings.HasPrefix(d, "55") { // 55 + DDD sem o número completo é improvável; mantém
		return d
	}
	return d
}

// resolveRecipient transforma o destino no JID que o WhatsApp realmente usa.
// Números brasileiros antigos são registrados sem o 9 (554198998431 e não 5541998998431):
// por isso consultamos o WhatsApp (com cache) em vez de montar o JID na mão.
func (s *Session) resolveRecipient(ctx context.Context, to string) (types.JID, error) {
	to = strings.TrimSpace(to)
	if strings.Contains(to, "@") || strings.Contains(to, "-") {
		return ParseTo(to)
	}
	d := normalizePhone(onlyDigits(to))
	if len(d) < 8 || len(d) >= 18 {
		return ParseTo(to)
	}
	s.numMu.Lock()
	if j, ok := s.numCache[d]; ok {
		s.numMu.Unlock()
		if j.IsEmpty() {
			return types.EmptyJID, fmt.Errorf("o número %s não tem WhatsApp", d)
		}
		return j, nil
	}
	s.numMu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := s.cli.IsOnWhatsApp(cctx, []string{"+" + d})
	if err != nil || len(res) == 0 {
		// consulta falhou: tenta com o número como veio
		return types.NewJID(d, types.DefaultUserServer), nil
	}
	j := types.EmptyJID
	if res[0].IsIn {
		j = res[0].JID.ToNonAD()
	}
	s.numMu.Lock()
	if len(s.numCache) > 50000 {
		s.numCache = map[string]types.JID{}
	}
	s.numCache[d] = j
	s.numMu.Unlock()
	if j.IsEmpty() {
		return types.EmptyJID, fmt.Errorf("o número %s não tem WhatsApp", d)
	}
	return j, nil
}
