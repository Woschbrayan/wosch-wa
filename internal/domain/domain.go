// Package domain contém os tipos trafegados entre engine, filas, ingestor e API.
// O engine converte tudo do protocolo para estes tipos; nenhum outro serviço conhece o whatsmeow.
package domain

import (
	"encoding/json"
	"time"
)

// Tipos de evento publicados em evt.<instancia>.<tipo>
const (
	EvtConnection      = "connection"
	EvtQR              = "qr"
	EvtMessagesUpsert  = "messages.upsert"
	EvtMessagesStatus  = "messages.status"
	EvtMessagesUpdate  = "messages.update"
	EvtChatsUpsert     = "chats.upsert"
	EvtContactsUpsert  = "contacts.upsert"
	EvtLIDMapping      = "lid.mapping"
	EvtLabelsEdit      = "labels.edit"
	EvtLabelsAssoc     = "labels.association"
	EvtGroupsUpsert    = "groups.upsert"
	EvtHistoryProgress = "history.progress"
	EvtCall            = "call"
	EvtPresence        = "presence"
	EvtChatsState      = "chats.state"
	EvtPicture         = "picture.update"
)

// ChatState vem do app state (arquivar, fixar, silenciar, marcar lida) feito em qualquer aparelho.
type ChatState struct {
	ChatJID    string     `json:"chat_jid"`
	Archived   *bool      `json:"archived,omitempty"`
	Pinned     *bool      `json:"pinned,omitempty"`
	Muted      *bool      `json:"muted,omitempty"`
	MutedUntil *time.Time `json:"muted_until,omitempty"`
	MarkedRead *bool      `json:"marked_read,omitempty"`
}

type PictureUpdate struct {
	JID       string `json:"jid"`
	Removed   bool   `json:"removed"`
	PictureID string `json:"picture_id,omitempty"`
}

// AllEvents lista os eventos que podem ser assinados por webhook.
var AllEvents = []string{EvtConnection, EvtQR, EvtMessagesUpsert, EvtMessagesStatus, EvtMessagesUpdate,
	EvtChatsUpsert, EvtContactsUpsert, EvtLIDMapping, EvtLabelsEdit, EvtLabelsAssoc, EvtGroupsUpsert,
	EvtHistoryProgress, EvtCall, EvtPresence, EvtChatsState, EvtPicture}

type Envelope struct {
	Instance int             `json:"instance_id"`
	Type     string          `json:"event"`
	TS       time.Time       `json:"timestamp"`
	Data     json.RawMessage `json:"data"`
}

// Fontes de mapeamento LID ↔ número
const (
	SrcAddressBook = 1
	SrcHistory     = 2
	SrcMessageAlt  = 3
	SrcGroup       = 4
	SrcLookup      = 5
	SrcPairing     = 6
)

var SourceNames = map[int]string{SrcAddressBook: "address_book", SrcHistory: "history_sync",
	SrcMessageAlt: "message", SrcGroup: "group", SrcLookup: "lookup", SrcPairing: "pairing"}

type LIDMapping struct {
	LID    string `json:"lid"`
	PN     string `json:"pn"`
	Source int    `json:"source"`
}

type Media struct {
	Mimetype   string `json:"mimetype,omitempty"`
	FileName   string `json:"file_name,omitempty"`
	Size       uint64 `json:"size,omitempty"`
	Seconds    uint32 `json:"seconds,omitempty"`
	PTT        bool   `json:"ptt,omitempty"`
	Width      uint32 `json:"width,omitempty"`
	Height     uint32 `json:"height,omitempty"`
	DirectPath string `json:"direct_path,omitempty"`
}

type Message struct {
	WaID        string    `json:"id"`
	ChatJID     string    `json:"chat_jid"`
	ChatAlt     string    `json:"chat_alt,omitempty"`
	SenderJID   string    `json:"sender_jid,omitempty"`
	SenderAlt   string    `json:"sender_alt,omitempty"`
	SenderPhone string    `json:"sender_phone,omitempty"`
	PushName    string    `json:"push_name,omitempty"`
	FromMe      bool      `json:"from_me"`
	IsGroup     bool      `json:"is_group"`
	TS          time.Time `json:"timestamp"`
	Type        string    `json:"type"`
	Body        string    `json:"body,omitempty"`
	Media       *Media    `json:"media,omitempty"`
	QuotedID    string    `json:"quoted_id,omitempty"`
	Mentions    []string  `json:"mentions,omitempty"`
	EditOf      string    `json:"edit_of,omitempty"`
	RevokeOf    string    `json:"revoke_of,omitempty"`
	ReactionTo  string    `json:"reaction_to,omitempty"`
	FromHistory bool      `json:"from_history,omitempty"`
	Raw         []byte    `json:"raw,omitempty"` // protobuf serializado (só entre serviços; removido do webhook)
}

type MessageStatus struct {
	ChatJID string    `json:"chat_jid"`
	IDs     []string  `json:"ids"`
	Status  int       `json:"status"` // 2 entregue, 3 lido, 4 reproduzido
	TS      time.Time `json:"timestamp"`
}

type Chat struct {
	JID        string     `json:"jid"`
	LID        string     `json:"lid,omitempty"`
	Phone      string     `json:"phone,omitempty"`
	Kind       int        `json:"kind"`
	Name       string     `json:"name,omitempty"`
	LastTS     *time.Time `json:"last_message_ts,omitempty"`
	Unread     int        `json:"unread_count"`
	Archived   bool       `json:"archived"`
	Pinned     bool       `json:"pinned"`
	MutedUntil *time.Time `json:"muted_until,omitempty"`
}

type Contact struct {
	JID           string `json:"jid"`
	LID           string `json:"lid,omitempty"`
	Phone         string `json:"phone,omitempty"`
	PhoneMasked   string `json:"phone_masked,omitempty"`
	SavedName     string `json:"saved_name,omitempty"`
	PushName      string `json:"push_name,omitempty"`
	BusinessName  string `json:"business_name,omitempty"`
	Username      string `json:"username,omitempty"`
	InAddressBook bool   `json:"in_address_book"`
	Source        int    `json:"source,omitempty"`
}

type Participant struct {
	JID         string `json:"jid"`
	LID         string `json:"lid,omitempty"`
	Phone       string `json:"phone,omitempty"`
	PhoneMasked string `json:"phone_masked,omitempty"`
	Role        int    `json:"role"`
}

type Group struct {
	JID          string        `json:"jid"`
	Name         string        `json:"name"`
	Topic        string        `json:"topic,omitempty"`
	OwnerPN      string        `json:"owner_pn,omitempty"`
	Created      *time.Time    `json:"created_at,omitempty"`
	LIDMode      bool          `json:"lid_addressing"`
	Participants []Participant `json:"participants"`
}

type Label struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Color   int    `json:"color"`
	Deleted bool   `json:"deleted"`
}

type LabelAssoc struct {
	ChatJID string `json:"chat_jid"`
	LabelID string `json:"label_id"`
	Labeled bool   `json:"labeled"`
}

type Connection struct {
	Status       string `json:"status"`
	Reason       string `json:"reason,omitempty"`
	JID          string `json:"jid,omitempty"`
	LID          string `json:"lid,omitempty"`
	PushName     string `json:"push_name,omitempty"`
	BusinessName string `json:"business_name,omitempty"`
	Platform     string `json:"platform,omitempty"`
}

type QR struct {
	Code       string `json:"qr,omitempty"`
	PNG        string `json:"qr_png_base64,omitempty"`
	PairCode   string `json:"pair_code,omitempty"`
	ExpiresSec int    `json:"expires_in,omitempty"`
}

// InstanceSettings é a configuração completa e editável de cada número.
type InstanceSettings struct {
	WebhookURL        string   `json:"webhook_url"`
	WebhookEvents     []string `json:"webhook_events"`
	WebhookSecret     string   `json:"webhook_secret"`
	RejectCalls       bool     `json:"reject_calls"`
	RejectCallMessage string   `json:"reject_call_message"`
	AlwaysOnline      bool     `json:"always_online"`
	ReadMessages      bool     `json:"read_messages"`
	IgnoreGroups      bool     `json:"ignore_groups"`
	IgnoreStatus      bool     `json:"ignore_status"`
	IgnoreChannels    bool     `json:"ignore_channels"`
	SyncFullHistory   bool     `json:"sync_full_history"`
	StoreRaw          bool     `json:"store_raw"`
	RatePerMinute     int      `json:"rate_per_minute"`
	DailyLimit        int      `json:"daily_limit"`
	JitterMinMs       int      `json:"jitter_min_ms"`
	JitterMaxMs       int      `json:"jitter_max_ms"`
	TypingSimulation  bool     `json:"typing_simulation"`
}

func DefaultSettings() InstanceSettings {
	return InstanceSettings{
		WebhookEvents:   []string{EvtConnection, EvtMessagesUpsert, EvtMessagesStatus},
		SyncFullHistory: true,
		StoreRaw:        true,
		RatePerMinute:   20,
		DailyLimit:      1000,
		JitterMinMs:     1200,
		JitterMaxMs:     4500,
	}
}

// SendRequest é o comando de envio colocado na fila send.<instancia>.
type SendRequest struct {
	JobID    int64           `json:"job_id"`
	Type     string          `json:"type"`
	To       string          `json:"to"`
	Text     string          `json:"text,omitempty"`
	QuotedID string          `json:"quoted_id,omitempty"`
	Mentions []string        `json:"mentions,omitempty"`
	Media    *SendMedia      `json:"media,omitempty"`
	Location *SendLocation   `json:"location,omitempty"`
	Contact  *SendContact    `json:"contact,omitempty"`
	Poll     *SendPoll       `json:"poll,omitempty"`
	TargetID string          `json:"target_id,omitempty"`
	Emoji    string          `json:"emoji,omitempty"`
	FromMe   *bool           `json:"target_from_me,omitempty"`
	Extra    json.RawMessage `json:"extra,omitempty"`
	NoDelay  bool            `json:"no_delay,omitempty"`
}

type SendMedia struct {
	URL      string `json:"url,omitempty"`
	Base64   string `json:"base64,omitempty"`
	Mimetype string `json:"mimetype,omitempty"`
	FileName string `json:"file_name,omitempty"`
	Caption  string `json:"caption,omitempty"`
	PTT      bool   `json:"ptt,omitempty"`
}

type SendLocation struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Name      string  `json:"name,omitempty"`
	Address   string  `json:"address,omitempty"`
}

type SendContact struct {
	Name  string `json:"name"`
	Phone string `json:"phone"`
}

type SendPoll struct {
	Question   string   `json:"question"`
	Options    []string `json:"options"`
	Selectable int      `json:"selectable_count"`
}

type SendResult struct {
	JobID  int64     `json:"job_id"`
	Status string    `json:"status"`
	ID     string    `json:"message_id,omitempty"`
	To     string    `json:"to"`
	TS     time.Time `json:"timestamp"`
	Error  string    `json:"error,omitempty"`
}

// Command é a requisição request/reply enviada para o engine dono da instância.
type Command struct {
	Action string          `json:"action"`
	Data   json.RawMessage `json:"data,omitempty"`
}

type CommandReply struct {
	OK    bool            `json:"ok"`
	Error string          `json:"error,omitempty"`
	Code  int             `json:"code,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
}
