package api

import (
	"net/http"
	"strings"
)

// relevantSQL diz se o contato tem interação real com o número: está na agenda,
// participa de um grupo da instância ou tem conversa privada com atividade.
// Os demais são "vistos de passagem" (só nome de perfil, vindos do histórico),
// e o WhatsApp não revela o número deles para ninguém.
func relevantSQL(t string) string {
	return strings.NewReplacer("T.", t+".").Replace(`(T.in_address_book
	OR EXISTS (SELECT 1 FROM group_participants gp JOIN chats g ON g.id=gp.chat_id
		WHERE g.instance_id=T.instance_id AND (gp.jid=T.jid OR (T.lid IS NOT NULL AND gp.lid=T.lid)))
	OR EXISTS (SELECT 1 FROM chat_aliases a JOIN chats ch ON ch.id=a.chat_id
		WHERE a.instance_id=T.instance_id AND ch.kind=1 AND ch.last_message_ts IS NOT NULL
		AND (a.jid=T.jid OR (T.lid IS NOT NULL AND a.jid=T.lid))))`)
}

type coverageRow struct {
	Key       string `json:"key"`
	Label     string `json:"label"`
	Hint      string `json:"hint"`
	Total     int64  `json:"total"`
	WithPhone int64  `json:"with_phone"`
	Percent   int    `json:"percent"`
}

func pct(a, b int64) int {
	if b == 0 {
		return 100
	}
	return int(a * 100 / b)
}

// coverage mostra quantos números reais temos, separado por tipo de contato.
func (s *Server) coverage(w http.ResponseWriter, r *http.Request) {
	inst := instID(r)
	ctx := r.Context()
	var rows []coverageRow
	add := func(key, label, hint, q string) {
		var total, phone int64
		if err := s.pool.QueryRow(ctx, q, inst).Scan(&total, &phone); err != nil {
			return
		}
		rows = append(rows, coverageRow{Key: key, Label: label, Hint: hint, Total: total, WithPhone: phone, Percent: pct(phone, total)})
	}
	add("conversations", "Conversas privadas", "Pessoas com quem há conversa no período",
		`SELECT count(*), count(phone) FROM chats WHERE instance_id=$1 AND kind=1 AND last_message_ts IS NOT NULL`)
	add("groups", "Participantes de grupos", "Membros dos seus grupos (grupos grandes podem ocultar números)",
		`SELECT count(DISTINCT COALESCE(gp.lid, gp.jid)), count(DISTINCT COALESCE(gp.lid, gp.jid)) FILTER (WHERE gp.phone IS NOT NULL)
		 FROM group_participants gp JOIN chats g ON g.id=gp.chat_id WHERE g.instance_id=$1`)
	add("address_book", "Agenda do celular", "Contatos salvos no aparelho",
		`SELECT count(*), count(phone) FROM contacts WHERE instance_id=$1 AND in_address_book`)

	var relTotal, relPhone, passTotal, passPhone int64
	_ = s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE r), count(*) FILTER (WHERE r AND phone IS NOT NULL),
		count(*) FILTER (WHERE NOT r), count(*) FILTER (WHERE NOT r AND phone IS NOT NULL)
		FROM (SELECT phone, `+relevantSQL("c")+` AS r FROM contacts c WHERE c.instance_id=$1) x`, inst).Scan(&relTotal, &relPhone, &passTotal, &passPhone)

	writeJSON(w, 200, map[string]any{
		"relevant": coverageRow{Key: "relevant", Label: "Contatos com interação", Hint: "Agenda, grupos e conversas",
			Total: relTotal, WithPhone: relPhone, Percent: pct(relPhone, relTotal)},
		"categories": rows,
		"passing": map[string]any{"total": passTotal, "with_phone": passPhone,
			"hint": "Vistos de passagem no histórico (só nome de perfil, sem conversa, agenda ou grupo em comum). O WhatsApp não revela o número deles."},
		"all": map[string]any{"total": relTotal + passTotal, "with_phone": relPhone + passPhone, "percent": pct(relPhone+passPhone, relTotal+passTotal)},
	})
}
