package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/nats-io/nats.go"

	"github.com/wosch/wosch-wa/internal/domain"
)

var sendTypes = []string{"text", "image", "video", "audio", "document", "sticker", "location", "contact", "poll", "reaction", "edit", "delete"}

type sendInput struct {
	domain.SendRequest
	Wait *bool `json:"wait"`
}

func validateSend(req *domain.SendRequest) string {
	if req.To == "" {
		return "to é obrigatório (número com DDI, ex.: 5541999999999, ou JID)"
	}
	switch req.Type {
	case "text":
		if req.Text == "" {
			return "text é obrigatório"
		}
	case "image", "video", "audio", "document", "sticker":
		if req.Media == nil || (req.Media.URL == "" && req.Media.Base64 == "") {
			return "media.url ou media.base64 é obrigatório"
		}
	case "location":
		if req.Location == nil {
			return "location é obrigatório"
		}
	case "contact":
		if req.Contact == nil || req.Contact.Phone == "" {
			return "contact.name e contact.phone são obrigatórios"
		}
	case "poll":
		if req.Poll == nil || len(req.Poll.Options) < 2 {
			return "poll.question e ao menos 2 poll.options são obrigatórios"
		}
	case "reaction", "edit", "revoke":
		if req.TargetID == "" {
			return "target_id (ID da mensagem) é obrigatório"
		}
	}
	return ""
}

func (s *Server) createJob(ctx context.Context, inst int, p *Principal, req *domain.SendRequest) error {
	return s.pool.QueryRow(ctx, `INSERT INTO send_jobs (instance_id, api_key_id, user_id, to_jid, type) VALUES ($1,$2,$3,$4,$5) RETURNING id`,
		inst, p.KeyID, p.UserID, req.To, req.Type).Scan(&req.JobID)
}

func (s *Server) sendMessage(w http.ResponseWriter, r *http.Request) {
	inst := instID(r)
	typ := chi.URLParam(r, "type")
	if !slices.Contains(sendTypes, typ) {
		writeErr(w, 404, "not_found", "tipo de envio inválido; use: text, image, video, audio, document, sticker, location, contact, poll, reaction, edit, delete")
		return
	}
	var in sendInput
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "invalid_body", err.Error())
		return
	}
	req := in.SendRequest
	req.Type = typ
	if typ == "delete" {
		req.Type = "revoke"
	}
	if msg := validateSend(&req); msg != "" {
		writeErr(w, 422, "validation", msg)
		return
	}
	var status string
	if err := s.pool.QueryRow(r.Context(), `SELECT status FROM instances WHERE id=$1`, inst).Scan(&status); err != nil {
		dbErr(w, err)
		return
	}
	if status != "connected" && status != "reconnecting" {
		writeErr(w, 409, "instance_not_connected", "a instância está "+status+": conecte antes de enviar")
		return
	}
	p := principal(r)
	if err := s.createJob(r.Context(), inst, p, &req); err != nil {
		dbErr(w, err)
		return
	}
	wait := in.Wait == nil || *in.Wait
	if !wait {
		if err := s.bus.EnqueueSend(r.Context(), inst, req, ""); err != nil {
			writeErr(w, 503, "queue_error", err.Error())
			return
		}
		writeJSON(w, 202, map[string]any{"job_id": req.JobID, "status": "queued", "to": req.To})
		return
	}
	inbox := nats.NewInbox()
	sub, err := s.bus.NC.SubscribeSync(inbox)
	if err != nil {
		writeErr(w, 503, "queue_error", err.Error())
		return
	}
	defer sub.Unsubscribe()
	if err := s.bus.EnqueueSend(r.Context(), inst, req, inbox); err != nil {
		writeErr(w, 503, "queue_error", err.Error())
		return
	}
	msg, err := sub.NextMsg(90 * time.Second)
	if err != nil {
		writeJSON(w, 202, map[string]any{"job_id": req.JobID, "status": "queued", "to": req.To,
			"note": "o envio continua na fila; consulte GET /jobs/{job_id}"})
		return
	}
	var res domain.SendResult
	_ = json.Unmarshal(msg.Data, &res)
	if res.Status == "failed" {
		writeJSON(w, 422, map[string]any{"job_id": res.JobID, "status": "failed", "to": res.To, "error": map[string]any{"code": "send_failed", "message": res.Error}})
		return
	}
	writeJSON(w, 200, res)
}

// sendBulk enfileira vários envios (disparo). O ritmo anti-ban da instância é respeitado pelo engine.
func (s *Server) sendBulk(w http.ResponseWriter, r *http.Request) {
	inst := instID(r)
	var in struct {
		Items []domain.SendRequest `json:"items"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "invalid_body", err.Error())
		return
	}
	if len(in.Items) == 0 || len(in.Items) > 5000 {
		writeErr(w, 422, "validation", "envie entre 1 e 5000 itens por requisição")
		return
	}
	p := principal(r)
	jobs := make([]map[string]any, 0, len(in.Items))
	rejected := []map[string]any{}
	for i := range in.Items {
		req := in.Items[i]
		if req.Type == "" {
			req.Type = "text"
		}
		if req.Type == "delete" {
			req.Type = "revoke"
		}
		if msg := validateSend(&req); msg != "" || !slices.Contains(append(sendTypes, "revoke"), req.Type) {
			if msg == "" {
				msg = "tipo inválido"
			}
			rejected = append(rejected, map[string]any{"index": i, "to": req.To, "error": msg})
			continue
		}
		if err := s.createJob(r.Context(), inst, p, &req); err != nil {
			dbErr(w, err)
			return
		}
		if err := s.bus.EnqueueSend(r.Context(), inst, req, ""); err != nil {
			rejected = append(rejected, map[string]any{"index": i, "to": req.To, "error": err.Error()})
			continue
		}
		jobs = append(jobs, map[string]any{"index": i, "job_id": req.JobID, "to": req.To})
	}
	writeJSON(w, 202, map[string]any{"queued": len(jobs), "rejected": rejected, "jobs": jobs})
}

func (s *Server) getJob(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "jobId"), 10, 64)
	var out struct {
		ID     int64      `json:"job_id"`
		To     string     `json:"to"`
		Type   string     `json:"type"`
		Status string     `json:"status"`
		WaID   *string    `json:"message_id"`
		Error  *string    `json:"error"`
		At     time.Time  `json:"created_at"`
		SentAt *time.Time `json:"sent_at"`
	}
	err := s.pool.QueryRow(r.Context(), `SELECT id, to_jid, type, status, wa_id, error, created_at, sent_at FROM send_jobs WHERE id=$1 AND instance_id=$2`,
		id, instID(r)).Scan(&out.ID, &out.To, &out.Type, &out.Status, &out.WaID, &out.Error, &out.At, &out.SentAt)
	if err != nil {
		dbErr(w, err)
		return
	}
	writeJSON(w, 200, out)
}
