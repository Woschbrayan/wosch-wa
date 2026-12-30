package api

import (
	"regexp"
	"strconv"
	"strings"
)

// Especificação OpenAPI gerada a partir desta lista. A página de documentação do painel lê /openapi.json.

type docParam struct {
	Name, In, Desc string
	Required       bool
	Example        any
}

type docResp struct {
	Code    int
	Desc    string
	Example any
}

type docRoute struct {
	Method, Path, Tag, Summary, Desc, Scope string
	Params                                  []docParam
	Body                                    any
	Responses                               []docResp
}

var tagDocs = []map[string]string{
	{"name": "Autenticação", "description": "Login do painel. Integrações usam chave de API no header X-API-Key."},
	{"name": "Instâncias", "description": "Cada instância é um número de WhatsApp conectado. Crie, conecte por QR code ou código e configure tudo."},
	{"name": "Conversas", "description": "Conversas e mensagens gravadas no banco (padrão: últimos 180 dias). Paginação por cursor."},
	{"name": "Envio", "description": "Envio de mensagens. Tudo passa pela fila da instância, respeitando o ritmo anti-ban configurado."},
	{"name": "Status e Canais", "description": "Status (stories) e canais ficam separados das conversas, como no WhatsApp."},
	{"name": "Contatos", "description": "Contatos com LID e número. phone vem null quando o WhatsApp oculta o número."},
	{"name": "Grupos", "description": "Gestão de grupos (requer a instância conectada)."},
	{"name": "Exportação", "description": "Download em CSV ou NDJSON, gerado em streaming."},
	{"name": "Chaves de API", "description": "Chaves com escopos e instâncias permitidas. A chave completa só aparece na criação."},
	{"name": "Usuários", "description": "Usuários do painel (somente admin)."},
	{"name": "Logs", "description": "Logs de requisições, eventos das instâncias, entregas de webhook e auditoria."},
}

var (
	exErr = func(code, msg string) map[string]any {
		return map[string]any{"error": map[string]any{"code": code, "message": msg}}
	}
	exSettings = map[string]any{
		"webhook_url": "https://seu-sistema.com/webhooks/whatsapp", "webhook_events": []string{"connection", "messages.upsert", "messages.status"},
		"webhook_secret": "a1b2••••••••", "reject_calls": true, "reject_call_message": "Não atendemos ligações, envie uma mensagem.",
		"always_online": false, "read_messages": false, "ignore_groups": false, "ignore_status": true, "ignore_channels": true,
		"sync_full_history": true, "store_raw": true, "rate_per_minute": 20, "daily_limit": 1000, "jitter_min_ms": 1200,
		"jitter_max_ms": 4500, "typing_simulation": true,
	}
	exInstance = map[string]any{
		"id": 1, "name": "Comercial", "phone": "5541999990000", "jid": "5541999990000@s.whatsapp.net", "lid": "102030405060708@lid",
		"push_name": "Wosch Comercial", "business_name": "Wosch Software", "platform": "android", "status": "connected", "status_reason": nil,
		"history_days": 180, "proxy_url": nil, "settings": exSettings, "worker": "engine-01", "engine_online": true,
		"created_by_name": "Ana Martins", "connected_at": "2026-11-25T13:02:11Z", "last_seen_at": "2026-11-25T14:40:00Z",
		"created_at": "2026-11-20T10:00:00Z", "chats": 1240, "contacts": 3180, "contacts_with_phone": 2950, "sent_today": 87,
	}
	exChat = map[string]any{
		"id": 8812, "jid": "5541988887777@s.whatsapp.net", "lid": "123456789012345@lid", "phone": "5541988887777", "kind": "private",
		"name": "Carlos Souza", "last_message_at": "2026-11-25T14:31:08Z", "last_message_preview": "Pode me enviar o orçamento?",
		"unread_count": 2, "archived": false, "pinned": true, "muted_until": nil, "muted": false, "participants": nil, "labels": []string{"Novo cliente"},
		"avatar_url": "/api/v1/instances/1/avatar/5541988887777@s.whatsapp.net",
	}
	exMessage = map[string]any{
		"id": 99120334, "message_id": "3EB0C431D2A1F0B7E9A2", "chat_id": 8812, "sender_jid": "5541988887777@s.whatsapp.net",
		"sender_phone": "5541988887777", "from_me": false, "timestamp": "2026-11-25T14:31:08Z", "type": "text",
		"body": "Pode me enviar o orçamento?", "media": nil, "quoted_id": nil, "status": nil, "edited": false, "deleted": false,
		"sender_name": "Carlos Souza",
	}
	exMessageMention = map[string]any{
		"id": 99120400, "message_id": "3EB0D7F1A2", "chat_id": 9001, "sender_jid": "5541977776666@s.whatsapp.net", "sender_phone": "5541977776666",
		"sender_name": "Bruno", "from_me": false, "timestamp": "2026-11-25T15:08:00Z", "type": "text", "body": "@90413406928909 consegue ver?",
		"body_rendered": "@Brayan (você) consegue ver?", "mentions": []any{map[string]any{"jid": "554198998431@s.whatsapp.net", "phone": "554198998431", "name": "Brayan (você)"}},
		"media": nil, "quoted_id": nil, "status": nil, "edited": false, "deleted": false,
	}
	exContact = map[string]any{
		"id": 501, "jid": "5541988887777@s.whatsapp.net", "lid": "123456789012345@lid", "phone": "5541988887777", "phone_masked": nil,
		"phone_source": "address_book", "saved_name": "Carlos Souza", "push_name": "Carlos", "business_name": nil, "username": nil,
		"in_address_book": true, "updated_at": "2026-11-25T13:05:00Z",
	}
	exContactLID = map[string]any{
		"id": 502, "jid": "987654321098765@lid", "lid": "987654321098765@lid", "phone": nil, "phone_masked": "+55∙∙∙∙∙∙∙∙21",
		"phone_source": nil, "saved_name": nil, "push_name": "Mari", "business_name": nil, "username": nil, "in_address_book": false,
		"updated_at": "2026-11-25T13:05:00Z",
	}
	exSent = map[string]any{"job_id": 4411, "status": "sent", "message_id": "3EB0A1B2C3D4E5F6A7B8", "to": "5541988887777", "timestamp": "2026-11-25T14:35:02Z"}
	exQR   = map[string]any{"status": "pairing", "qr": "2@hX9k...,Gq1...,AbC...", "qr_png_base64": "iVBORw0KGgoAAAANSUhEUgAA...", "pair_code": "", "expires_in": 60}
	idP    = docParam{Name: "id", In: "path", Desc: "ID da instância", Required: true, Example: 1}
	curP   = docParam{Name: "cursor", In: "query", Desc: "Cursor da página seguinte (next_cursor da resposta anterior)"}
	limP   = func(def, max int) docParam {
		return docParam{Name: "limit", In: "query", Desc: "Itens por página (padrão " + strconv.Itoa(def) + ", máximo " + strconv.Itoa(max) + ")", Example: def}
	}
	daysP = docParam{Name: "days", In: "query", Desc: "Janela em dias (padrão 180)", Example: 180}
	e401  = docResp{401, "Credencial ausente ou inválida", exErr("unauthorized", "chave de API inválida, revogada ou expirada")}
	e403  = docResp{403, "Sem permissão", exErr("forbidden", "permissão necessária: messages:send")}
	e404  = docResp{404, "Não encontrado", exErr("not_found", "instância não encontrada")}
	e409  = docResp{409, "Instância não conectada", exErr("instance_not_running", "a instância não está ativa: conecte-a primeiro")}
	e422  = docResp{422, "Validação", exErr("validation", "to é obrigatório (número com DDI, ex.: 5541999999999, ou JID)")}
)

func sendRoute(typ, summary, desc string, body map[string]any) docRoute {
	return docRoute{Method: "POST", Path: "/instances/{id}/messages/" + typ, Tag: "Envio", Summary: summary, Desc: desc, Scope: "messages:send",
		Params: []docParam{idP}, Body: body,
		Responses: []docResp{{200, "Enviado (wait=true, padrão)", exSent},
			{202, "Na fila (wait=false ou envio demorou mais de 90s)", map[string]any{"job_id": 4411, "status": "queued", "to": "5541988887777"}},
			{422, "Falha no envio ou validação", map[string]any{"job_id": 4411, "status": "failed", "to": "5541988887777", "error": map[string]any{"code": "send_failed", "message": "limite diário de 1000 envios atingido"}}},
			e409, e401, e403}}
}

var docRoutes = []docRoute{
	// ---------- Autenticação ----------
	{Method: "POST", Path: "/auth/login", Tag: "Autenticação", Summary: "Entrar no painel", Desc: "Retorna um token de sessão (wss_...) e grava o cookie do painel. Integrações devem usar chave de API.",
		Body:      map[string]any{"email": "admin@wosch.local", "password": "sua-senha"},
		Responses: []docResp{{200, "Login feito", map[string]any{"token": "wss_Q8f...", "expires_at": "2026-11-26T02:00:00Z", "user": map[string]any{"id": 1, "name": "Ana Martins", "email": "admin@wosch.local", "role": "admin"}}}, {401, "Credenciais incorretas", exErr("invalid_credentials", "e-mail ou senha incorretos")}}},
	{Method: "GET", Path: "/auth/me", Tag: "Autenticação", Summary: "Quem sou eu", Desc: "Mostra o usuário ou a chave de API que está autenticando a requisição.",
		Responses: []docResp{{200, "OK", map[string]any{"type": "api_key", "name": "Integração CRM", "role": "key", "api_key_id": 3, "scopes": []string{"messages:send", "messages:read"}, "instance_ids": []int{1, 2}}}, e401}},
	{Method: "POST", Path: "/auth/logout", Tag: "Autenticação", Summary: "Sair", Responses: []docResp{{200, "OK", map[string]any{"ok": true}}}},

	// ---------- Instâncias ----------
	{Method: "GET", Path: "/instances", Tag: "Instâncias", Summary: "Listar instâncias", Scope: "instances:read",
		Desc:      "Lista os números com status, contadores e configuração. Chaves restritas só veem as instâncias permitidas.",
		Params:    []docParam{{Name: "status", In: "query", Desc: "Filtrar por status: connected, disconnected, pairing, reconnecting, logged_out, banned", Example: "connected"}},
		Responses: []docResp{{200, "OK", map[string]any{"data": []any{exInstance}}}, e401}},
	{Method: "POST", Path: "/instances", Tag: "Instâncias", Summary: "Criar instância", Scope: "instances:write",
		Desc:      "Cria a instância. Depois chame /connect para parear. O webhook_secret completo só aparece nesta resposta.",
		Body:      map[string]any{"name": "Comercial", "history_days": 180, "settings": map[string]any{"webhook_url": "https://seu-sistema.com/webhooks/whatsapp", "reject_calls": true}},
		Responses: []docResp{{201, "Criada", exInstance}, e422, e401}},
	{Method: "GET", Path: "/instances/{id}", Tag: "Instâncias", Summary: "Detalhar instância", Scope: "instances:read", Params: []docParam{idP},
		Responses: []docResp{{200, "OK", exInstance}, e404}},
	{Method: "PATCH", Path: "/instances/{id}", Tag: "Instâncias", Summary: "Alterar configuração", Scope: "instances:write", Params: []docParam{idP},
		Desc:      "Merge parcial: envie só o que muda. A configuração é aplicada na hora se a instância estiver ativa; proxy exige restart.",
		Body:      map[string]any{"name": "Comercial SP", "history_days": 180, "proxy_url": "socks5://user:pass@10.0.0.5:1080", "settings": map[string]any{"rate_per_minute": 15, "typing_simulation": true, "webhook_events": []string{"messages.upsert", "messages.status", "connection"}}},
		Responses: []docResp{{200, "Atualizada", map[string]any{"instance": exInstance, "applied_live": true, "restart_required": true}}, e422}},
	{Method: "DELETE", Path: "/instances/{id}", Tag: "Instâncias", Summary: "Excluir instância", Scope: "instances:write", Params: []docParam{idP},
		Desc: "Desloga o número e apaga todos os dados da instância em segundo plano.", Responses: []docResp{{202, "Exclusão iniciada", map[string]any{"deleting": true}}}},
	{Method: "POST", Path: "/instances/{id}/connect", Tag: "Instâncias", Summary: "Conectar (QR code ou código)", Scope: "instances:write", Params: []docParam{idP},
		Desc: "method=qr devolve o QR em texto e PNG base64 (renova a cada ~20s: acompanhe por GET /qr ou WebSocket evento qr). " +
			"method=code devolve um código de 8 caracteres para digitar em WhatsApp > Aparelhos conectados > Conectar com número de telefone.",
		Body: map[string]any{"method": "code", "phone": "5541999990000"},
		Responses: []docResp{{200, "Pareamento iniciado", map[string]any{"status": "pairing", "qr": "2@hX9k...", "qr_png_base64": "iVBORw0KGgo...", "pair_code": "WSCH-4K7Q", "expires_in": 60}},
			{200, "Já pareada", map[string]any{"status": "already_paired", "detail": map[string]any{"status": "connected", "logged_in": true}}}, e422}},
	{Method: "GET", Path: "/instances/{id}/qr", Tag: "Instâncias", Summary: "QR code atual", Scope: "instances:read", Params: []docParam{idP},
		Responses: []docResp{{200, "OK", exQR}, {409, "Já conectada", exErr("engine_error", "instância já está conectada")}}},
	{Method: "GET", Path: "/instances/{id}/status", Tag: "Instâncias", Summary: "Status ao vivo", Scope: "instances:read", Params: []docParam{idP},
		Responses: []docResp{{200, "OK", map[string]any{"status": "connected", "logged_in": true, "connected": true, "worker": "engine-01", "jid": "5541999990000@s.whatsapp.net", "lid": "102030405060708@lid", "push_name": "Wosch Comercial", "platform": "android"}}}},
	{Method: "POST", Path: "/instances/{id}/restart", Tag: "Instâncias", Summary: "Reconectar", Scope: "instances:write", Params: []docParam{idP}, Responses: []docResp{{200, "OK", map[string]any{"status": "connecting"}}, e409}},
	{Method: "POST", Path: "/instances/{id}/disconnect", Tag: "Instâncias", Summary: "Desligar (mantém a sessão)", Scope: "instances:write", Params: []docParam{idP},
		Desc: "Para a conexão sem deslogar. Use /connect para religar sem ler QR de novo.", Responses: []docResp{{200, "OK", map[string]any{"status": "disconnected"}}}},
	{Method: "POST", Path: "/instances/{id}/logout", Tag: "Instâncias", Summary: "Deslogar o número", Scope: "instances:write", Params: []docParam{idP},
		Desc: "Remove o aparelho do WhatsApp. Para conectar de novo será preciso novo QR/código.", Responses: []docResp{{200, "OK", map[string]any{"status": "logged_out"}}}},
	{Method: "POST", Path: "/instances/{id}/webhook/test", Tag: "Instâncias", Summary: "Testar webhook", Scope: "instances:write", Params: []docParam{idP},
		Responses: []docResp{{200, "Resultado", map[string]any{"url": "https://seu-sistema.com/webhooks/whatsapp", "status_code": 200, "latency_ms": 143, "ok": true}}}},
	{Method: "POST", Path: "/instances/{id}/sync/contacts", Tag: "Instâncias", Summary: "Ressincronizar contatos", Scope: "instances:write", Params: []docParam{idP}, Responses: []docResp{{200, "OK", map[string]any{"started": true}}, e409}},
	{Method: "POST", Path: "/instances/{id}/sync/groups", Tag: "Instâncias", Summary: "Ressincronizar grupos", Scope: "instances:write", Params: []docParam{idP},
		Responses: []docResp{{200, "OK", []any{map[string]any{"jid": "120363025246125486@g.us", "name": "Equipe Vendas", "participants": 18, "lid_addressing": true}}}, e409}},

	// ---------- Conversas ----------
	{Method: "GET", Path: "/instances/{id}/chats", Tag: "Conversas", Summary: "Listar conversas", Scope: "messages:read",
		Desc: "Ordenadas pela última mensagem. Por padrão traz conversas com atividade nos últimos 180 dias.",
		Params: []docParam{idP, limP(50, 500), curP, daysP, {Name: "kind", In: "query", Desc: "private, group, channel ou broadcast; aceita lista: private,group", Example: "private,group"},
			{Name: "state", In: "query", Desc: "archived, not_archived, pinned, muted ou unread"},
			{Name: "label", In: "query", Desc: "Filtrar por etiqueta (id ou nome)"}, {Name: "unread", In: "query", Desc: "true = só não lidas"}, {Name: "q", In: "query", Desc: "Busca por nome ou número"}},
		Responses: []docResp{{200, "OK", map[string]any{"data": []any{exChat}, "next_cursor": "MTczMjU0NDY2ODAwMDAwMDAwMHw4ODEy"}}}},
	{Method: "GET", Path: "/instances/{id}/chats/{chatId}", Tag: "Conversas", Summary: "Detalhar conversa",
		Desc: "chatId aceita o ID interno, o número (5541...) ou o JID (@lid, @g.us). Em grupos traz os participantes.", Scope: "messages:read",
		Params:    []docParam{idP, {Name: "chatId", In: "path", Required: true, Desc: "ID, número ou JID", Example: "5541988887777"}},
		Responses: []docResp{{200, "OK", map[string]any{"chat": exChat, "aliases": []string{"5541988887777@s.whatsapp.net", "123456789012345@lid"}}}, e404}},
	{Method: "GET", Path: "/instances/{id}/chats/{chatId}/messages", Tag: "Conversas", Summary: "Mensagens da conversa", Scope: "messages:read",
		Desc:      "Mais recentes primeiro. Use next_cursor para carregar as anteriores.",
		Params:    []docParam{idP, {Name: "chatId", In: "path", Required: true, Desc: "ID, número ou JID", Example: 8812}, limP(50, 500), curP, daysP},
		Responses: []docResp{{200, "OK", map[string]any{"data": []any{exMessage, exMessageMention}, "next_cursor": nil}}}},
	{Method: "POST", Path: "/instances/{id}/chats/{chatId}/history", Tag: "Conversas", Summary: "Buscar mensagens mais antigas no celular", Scope: "messages:write",
		Desc:   "Pede ao celular mensagens anteriores à mais antiga que temos. Elas chegam de forma assíncrona (evento history.progress).",
		Params: []docParam{idP, {Name: "chatId", In: "path", Required: true, Example: 8812}}, Body: map[string]any{"count": 100},
		Responses: []docResp{{200, "Pedido enviado", map[string]any{"requested": true}}, e409}},
	{Method: "POST", Path: "/instances/{id}/chats/read", Tag: "Conversas", Summary: "Marcar como lida", Scope: "messages:write", Params: []docParam{idP},
		Body: map[string]any{"chat": "5541988887777", "ids": []string{"3EB0C431D2A1F0B7E9A2"}}, Responses: []docResp{{200, "OK", map[string]any{"ok": true}}}},
	{Method: "GET", Path: "/instances/{id}/messages", Tag: "Conversas", Summary: "Todas as mensagens (ordem cronológica)", Scope: "messages:read",
		Desc:      "Para sincronizar com CRM/BI: percorre todas as mensagens da instância desde 'since', da mais antiga para a mais nova.",
		Params:    []docParam{idP, limP(100, 1000), curP, daysP, {Name: "since", In: "query", Desc: "Data inicial RFC3339", Example: "2026-06-01T00:00:00Z"}},
		Responses: []docResp{{200, "OK", map[string]any{"data": []any{exMessage}, "next_cursor": "MTczMjU0NDY2ODAwMDAwMDAwMHw5OTEyMDMzNA"}}}},
	{Method: "GET", Path: "/instances/{id}/messages/{waId}/media", Tag: "Conversas", Summary: "Baixar mídia da mensagem", Scope: "messages:read",
		Desc:      "Baixa e descriptografa a mídia sob demanda. Mídias muito antigas podem ter expirado no servidor do WhatsApp (410).",
		Params:    []docParam{idP, {Name: "waId", In: "path", Required: true, Example: "3EB0C431D2A1F0B7E9A2"}},
		Responses: []docResp{{200, "Arquivo binário com o Content-Type da mídia", nil}, {410, "Expirada", exErr("engine_error", "mídia indisponível no servidor do WhatsApp")}}},

	// ---------- Envio ----------
	sendRoute("text", "Enviar texto", "Aceita resposta (quoted_id) e menções. Com typing_simulation, mostra 'digitando...' antes.",
		map[string]any{"to": "5541988887777", "text": "Olá! Segue o orçamento.", "quoted_id": "", "mentions": []string{}, "wait": true}),
	sendRoute("image", "Enviar imagem", "Envie media.url (baixamos o arquivo) ou media.base64.",
		map[string]any{"to": "5541988887777", "media": map[string]any{"url": "https://exemplo.com/foto.jpg", "caption": "Nosso catálogo"}}),
	sendRoute("video", "Enviar vídeo", "MP4 (H.264/AAC) é o formato mais compatível.",
		map[string]any{"to": "5541988887777", "media": map[string]any{"url": "https://exemplo.com/video.mp4", "caption": "Demonstração"}}),
	sendRoute("audio", "Enviar áudio", "ptt=true envia como áudio gravado (onda sonora). Arquivos que não são ogg/opus são convertidos via ffmpeg, se instalado.",
		map[string]any{"to": "5541988887777", "media": map[string]any{"url": "https://exemplo.com/audio.mp3", "ptt": true}}),
	sendRoute("document", "Enviar documento", "", map[string]any{"to": "5541988887777", "media": map[string]any{"url": "https://exemplo.com/proposta.pdf", "file_name": "Proposta.pdf", "caption": "Proposta comercial"}}),
	sendRoute("sticker", "Enviar figurinha", "Imagem WEBP 512x512.", map[string]any{"to": "5541988887777", "media": map[string]any{"url": "https://exemplo.com/figurinha.webp"}}),
	sendRoute("location", "Enviar localização", "", map[string]any{"to": "5541988887777", "location": map[string]any{"latitude": -25.4284, "longitude": -49.2733, "name": "Wosch Software", "address": "Curitiba - PR"}}),
	sendRoute("contact", "Enviar contato (vCard)", "", map[string]any{"to": "5541988887777", "contact": map[string]any{"name": "Suporte Wosch", "phone": "5541999990000"}}),
	sendRoute("poll", "Enviar enquete", "", map[string]any{"to": "120363025246125486@g.us", "poll": map[string]any{"question": "Melhor horário para a reunião?", "options": []string{"09h", "14h", "17h"}, "selectable_count": 1}}),
	sendRoute("reaction", "Reagir a uma mensagem", "Envie emoji vazio para remover a reação.", map[string]any{"to": "5541988887777", "target_id": "3EB0C431D2A1F0B7E9A2", "emoji": "👍"}),
	sendRoute("edit", "Editar mensagem enviada", "O WhatsApp permite editar até 15 minutos após o envio.", map[string]any{"to": "5541988887777", "target_id": "3EB0A1B2C3D4E5F6A7B8", "text": "Texto corrigido"}),
	sendRoute("delete", "Apagar para todos", "target_from_me=false apaga mensagem de outro participante (somente admin de grupo).", map[string]any{"to": "5541988887777", "target_id": "3EB0A1B2C3D4E5F6A7B8"}),
	{Method: "POST", Path: "/instances/{id}/messages/bulk", Tag: "Envio", Summary: "Disparo em massa", Scope: "messages:send", Params: []docParam{idP},
		Desc:      "Enfileira até 5000 envios. O engine respeita rate_per_minute, jitter e daily_limit da instância. Acompanhe cada job por GET /jobs/{jobId} ou pelo webhook.",
		Body:      map[string]any{"items": []any{map[string]any{"type": "text", "to": "5541988887777", "text": "Olá Carlos!"}, map[string]any{"type": "image", "to": "5541977776666", "media": map[string]any{"url": "https://exemplo.com/promo.jpg", "caption": "Promoção"}}}},
		Responses: []docResp{{202, "Enfileirado", map[string]any{"queued": 2, "rejected": []any{}, "jobs": []any{map[string]any{"index": 0, "job_id": 4412, "to": "5541988887777"}, map[string]any{"index": 1, "job_id": 4413, "to": "5541977776666"}}}}}},
	{Method: "GET", Path: "/instances/{id}/jobs/{jobId}", Tag: "Envio", Summary: "Status de um envio", Scope: "messages:read",
		Params:    []docParam{idP, {Name: "jobId", In: "path", Required: true, Example: 4411}},
		Responses: []docResp{{200, "OK", map[string]any{"job_id": 4411, "to": "5541988887777", "type": "text", "status": "sent", "message_id": "3EB0A1B2C3D4E5F6A7B8", "error": nil, "created_at": "2026-11-25T14:35:00Z", "sent_at": "2026-11-25T14:35:02Z"}}, e404}},
	{Method: "POST", Path: "/instances/{id}/presence", Tag: "Envio", Summary: "Presença (digitando / gravando / online)", Scope: "messages:send", Params: []docParam{idP},
		Desc: "Sem 'to': online/offline global (state available|unavailable). Com 'to': composing, recording ou paused no chat.",
		Body: map[string]any{"to": "5541988887777", "state": "composing"}, Responses: []docResp{{200, "OK", map[string]any{"ok": true}}}},

	// ---------- Contatos ----------
	{Method: "GET", Path: "/instances/{id}/contacts", Tag: "Contatos", Summary: "Listar contatos", Scope: "contacts:read",
		Desc: "Inclui agenda do celular, quem conversou e participantes de grupos. phone_source diz de onde veio o número.",
		Params: []docParam{idP, limP(100, 1000), curP, {Name: "has_phone", In: "query", Desc: "true = só com número; false = só LID"},
			{Name: "in_address_book", In: "query", Desc: "true = só salvos na agenda"},
			{Name: "origin", In: "query", Desc: "interacted = agenda, grupos ou conversa; passing = vistos de passagem"}, {Name: "q", In: "query", Desc: "Busca por nome ou número"}},
		Responses: []docResp{{200, "OK", map[string]any{"data": []any{exContact, exContactLID}, "next_cursor": nil, "summary": map[string]any{"total": 3180, "with_phone": 2950, "only_lid": 230}}}}},
	{Method: "GET", Path: "/instances/{id}/coverage", Tag: "Contatos", Summary: "Cobertura de números por tipo de contato", Scope: "contacts:read", Params: []docParam{idP},
		Desc: "Quantos contatos têm número real, separado em conversas, grupos e agenda. 'passing' são contatos vistos só de passagem no histórico: o WhatsApp não revela o número deles.",
		Responses: []docResp{{200, "OK", map[string]any{
			"relevant": map[string]any{"key": "relevant", "label": "Contatos com interação", "total": 1200, "with_phone": 1185, "percent": 98},
			"categories": []any{map[string]any{"key": "conversations", "label": "Conversas privadas", "total": 26, "with_phone": 26, "percent": 100},
				map[string]any{"key": "groups", "label": "Participantes de grupos", "total": 1050, "with_phone": 1035, "percent": 98},
				map[string]any{"key": "address_book", "label": "Agenda do celular", "total": 604, "with_phone": 604, "percent": 100}},
			"passing": map[string]any{"total": 1060, "with_phone": 0}, "all": map[string]any{"total": 3637, "with_phone": 2556, "percent": 70}}}}},
	{Method: "POST", Path: "/instances/{id}/contacts/check", Tag: "Contatos", Summary: "Verificar números no WhatsApp", Scope: "contacts:read", Params: []docParam{idP},
		Desc:      "Confere até 500 números. Também aprende o LID de cada um, o que resolve chats @lid futuros dessas pessoas.",
		Body:      map[string]any{"phones": []string{"5541988887777", "5511900000000"}},
		Responses: []docResp{{200, "OK", []any{map[string]any{"query": "+5541988887777", "exists": true, "jid": "5541988887777@s.whatsapp.net", "phone": "5541988887777", "lid": "123456789012345@lid", "is_business": false}, map[string]any{"query": "+5511900000000", "exists": false}}}, e409}},
	{Method: "GET", Path: "/instances/{id}/contacts/{jid}/photo", Tag: "Contatos", Summary: "Foto de perfil", Scope: "contacts:read",
		Params:    []docParam{idP, {Name: "jid", In: "path", Required: true, Example: "5541988887777"}},
		Responses: []docResp{{200, "OK", map[string]any{"url": "https://pps.whatsapp.net/v/t61...", "id": "1732544668"}}}},
	{Method: "GET", Path: "/instances/{id}/stories", Tag: "Status e Canais", Summary: "Status (stories) por pessoa", Scope: "messages:read",
		Desc:   "Status recebidos e publicados, agrupados por autor, do mais recente para o mais antigo. Padrão: últimas 24h (como no WhatsApp). Requer ignore_status desligado.",
		Params: []docParam{idP, {Name: "hours", In: "query", Desc: "Janela em horas (padrão 24, máximo 720)", Example: 24}},
		Responses: []docResp{{200, "OK", map[string]any{"hours": 24, "total": 3, "data": []any{map[string]any{"jid": "5541988887777@s.whatsapp.net", "name": "Carlos Souza", "phone": "5541988887777",
			"avatar_url": "/api/v1/instances/1/avatar/5541988887777%40s.whatsapp.net", "from_me": false, "count": 2, "last_at": "2026-11-25T15:21:03Z",
			"items": []any{map[string]any{"message_id": "3EB0F1", "type": "image", "body": "Bom dia!", "timestamp": "2026-11-25T09:10:00Z", "media": map[string]any{"mimetype": "image/jpeg"}}}}}}}}},
	{Method: "GET", Path: "/instances/{id}/channels", Tag: "Status e Canais", Summary: "Listar canais seguidos", Scope: "messages:read", Params: []docParam{idP},
		Responses: []docResp{{200, "OK", map[string]any{"data": []any{map[string]any{"id": 120, "jid": "120363162324642827@newsletter", "name": "Banda B | Notícias do Paraná",
			"last_post_at": "2026-11-25T15:24:00Z", "last_post_preview": "Caçamba do Bem se une a...", "unread_count": 0, "muted": true, "posts": 30,
			"avatar_url": "/api/v1/instances/1/avatar/120363162324642827%40newsletter"}}}}}},
	{Method: "POST", Path: "/instances/{id}/channels/{jid}/sync", Tag: "Status e Canais", Summary: "Buscar posts recentes do canal", Scope: "messages:write",
		Desc:   "O histórico do celular não traz posts de canais. Esta rota busca os últimos posts direto no WhatsApp e grava no banco. Depois leia com GET /chats/{chatId}/messages.",
		Params: []docParam{idP, {Name: "jid", In: "path", Required: true, Example: "120363162324642827@newsletter"}}, Body: map[string]any{"count": 50},
		Responses: []docResp{{200, "OK", map[string]any{"fetched": 50}}, e409}},
	{Method: "GET", Path: "/instances/{id}/avatar/{jid}", Tag: "Contatos", Summary: "Foto de perfil (contato, grupo ou chat)", Scope: "contacts:read",
		Desc: "Redireciona (302) para a imagem na CDN do WhatsApp. Fica em cache por 12h, inclusive \"sem foto\" (404). Use direto em <img src>. full=true traz a foto grande; format=json devolve a URL.",
		Params: []docParam{idP, {Name: "jid", In: "path", Required: true, Desc: "Número, JID @s.whatsapp.net, @lid ou grupo @g.us", Example: "5541988887777"},
			{Name: "full", In: "query", Desc: "true = foto em alta resolução"}, {Name: "format", In: "query", Desc: "json = devolve {url} em vez de redirecionar"}},
		Responses: []docResp{{302, "Redireciona para a imagem", nil}, {200, "format=json", map[string]any{"url": "https://pps.whatsapp.net/v/t61.24694-24/..."}}, {404, "Sem foto ou foto privada", nil}}},
	{Method: "POST", Path: "/instances/{id}/sync/appstate", Tag: "Instâncias", Summary: "Ressincronizar app state", Scope: "instances:write", Params: []docParam{idP},
		Desc:      "Baixa de novo do celular: conversas arquivadas, fixadas, silenciadas, marcadas como não lidas, etiquetas e nomes da agenda.",
		Responses: []docResp{{200, "Iniciado", map[string]any{"started": true}}, e409}},
	{Method: "GET", Path: "/instances/{id}/labels", Tag: "Contatos", Summary: "Listar etiquetas", Scope: "contacts:read", Params: []docParam{idP},
		Desc:      "Somente contas WhatsApp Business.",
		Responses: []docResp{{200, "OK", map[string]any{"data": []any{map[string]any{"id": 12, "label_id": "3", "name": "Novo cliente", "color": 1, "deleted": false, "chats": 41}}}}}},

	// ---------- Grupos ----------
	{Method: "GET", Path: "/instances/{id}/groups", Tag: "Grupos", Summary: "Listar grupos (do banco)", Scope: "groups:read", Params: []docParam{idP},
		Responses: []docResp{{200, "OK", map[string]any{"data": []any{map[string]any{"chat_id": 9001, "jid": "120363025246125486@g.us", "name": "Equipe Vendas", "participants": 18, "participants_with_phone": 15, "last_message_at": "2026-11-25T12:00:00Z"}}}}}},
	{Method: "POST", Path: "/instances/{id}/groups", Tag: "Grupos", Summary: "Criar grupo", Scope: "groups:write", Params: []docParam{idP},
		Body: map[string]any{"name": "Projeto Acme", "participants": []string{"5541988887777", "5541977776666"}}, Responses: []docResp{{200, "Criado", map[string]any{"jid": "120363111111111111@g.us", "name": "Projeto Acme"}}}},
	{Method: "GET", Path: "/instances/{id}/groups/{jid}", Tag: "Grupos", Summary: "Informações ao vivo do grupo", Scope: "groups:read",
		Params: []docParam{idP, {Name: "jid", In: "path", Required: true, Example: "120363025246125486@g.us"}},
		Responses: []docResp{{200, "OK", map[string]any{"jid": "120363025246125486@g.us", "name": "Equipe Vendas", "topic": "Metas do mês", "lid_addressing": true,
			"participants": []any{map[string]any{"jid": "123456789012345@lid", "lid": "123456789012345@lid", "phone": "5541988887777", "is_admin": true}, map[string]any{"jid": "987654321098765@lid", "lid": "987654321098765@lid", "phone_masked": "+55∙∙∙∙∙∙∙∙21", "is_admin": false}}}}}},
	{Method: "PATCH", Path: "/instances/{id}/groups/{jid}", Tag: "Grupos", Summary: "Alterar nome/descrição", Scope: "groups:write",
		Params: []docParam{idP, {Name: "jid", In: "path", Required: true}}, Body: map[string]any{"name": "Equipe Vendas 2026", "topic": "Novas metas"}, Responses: []docResp{{200, "OK", map[string]any{"updated": true}}}},
	{Method: "POST", Path: "/instances/{id}/groups/{jid}/participants", Tag: "Grupos", Summary: "Adicionar/remover/promover", Scope: "groups:write",
		Params: []docParam{idP, {Name: "jid", In: "path", Required: true}}, Body: map[string]any{"action": "add", "participants": []string{"5541966665555"}},
		Responses: []docResp{{200, "OK", []any{map[string]any{"jid": "5541966665555@s.whatsapp.net", "error": 0}}}}},
	{Method: "GET", Path: "/instances/{id}/groups/{jid}/invite", Tag: "Grupos", Summary: "Link de convite", Scope: "groups:read",
		Params:    []docParam{idP, {Name: "jid", In: "path", Required: true}, {Name: "reset", In: "query", Desc: "true = gera novo link"}},
		Responses: []docResp{{200, "OK", map[string]any{"invite_link": "https://chat.whatsapp.com/AbCdEf123456"}}}},
	{Method: "POST", Path: "/instances/{id}/groups/{jid}/leave", Tag: "Grupos", Summary: "Sair do grupo", Scope: "groups:write",
		Params: []docParam{idP, {Name: "jid", In: "path", Required: true}}, Responses: []docResp{{200, "OK", map[string]any{"left": true}}}},

	// ---------- Exportação ----------
	{Method: "GET", Path: "/instances/{id}/export/{kind}", Tag: "Exportação", Summary: "Exportar dados", Scope: "contacts:read",
		Desc: "kind: contacts, chats, messages, labels, groups. CSV com BOM (abre direto no Excel) ou NDJSON (uma linha JSON por registro).",
		Params: []docParam{idP, {Name: "kind", In: "path", Required: true, Desc: "contacts | chats | messages | labels | groups", Example: "contacts"},
			{Name: "format", In: "query", Desc: "csv (padrão) ou ndjson", Example: "csv"}, daysP},
		Responses: []docResp{{200, "Arquivo em streaming", "id,jid,lid,phone,phone_masked,saved_name,push_name,business_name,in_address_book\n501,5541988887777@s.whatsapp.net,123456789012345@lid,5541988887777,,Carlos Souza,Carlos,,true"}}},

	// ---------- Chaves ----------
	{Method: "GET", Path: "/api-keys", Tag: "Chaves de API", Summary: "Listar chaves", Desc: "Admin vê todas; demais usuários veem as próprias. Mostra quem gerou, último uso e requisições em 24h.",
		Responses: []docResp{{200, "OK", map[string]any{"data": []any{map[string]any{"id": 3, "name": "Integração CRM", "prefix": "wsk_8fKq2mZp", "scopes": []string{"messages:send", "messages:read"}, "instance_ids": []int{1, 2},
			"created_by": 1, "created_by_name": "Ana Martins", "created_by_email": "ana@wosch.com.br", "last_used_at": "2026-11-25T14:35:00Z", "last_used_ip": "177.10.20.30",
			"expires_at": nil, "revoked_at": nil, "revoked_by_name": nil, "created_at": "2026-11-20T10:00:00Z", "requests_24h": 1520}}, "available_scopes": validScopes}}}},
	{Method: "POST", Path: "/api-keys", Tag: "Chaves de API", Summary: "Gerar chave", Scope: "keys:write",
		Desc:      "scopes: * (tudo) ou lista. instance_ids vazio = todas as instâncias. A chave completa aparece somente nesta resposta.",
		Body:      map[string]any{"name": "Integração CRM", "scopes": []string{"messages:send", "messages:read", "contacts:read"}, "instance_ids": []int{1, 2}, "expires_in_days": 365},
		Responses: []docResp{{201, "Gerada", map[string]any{"id": 3, "name": "Integração CRM", "key": "wsk_8fKq2mZpXr...", "prefix": "wsk_8fKq2mZp", "scopes": []string{"messages:send", "messages:read", "contacts:read"}, "instance_ids": []int{1, 2}, "expires_at": "2027-11-25T14:00:00Z", "created_by_name": "Ana Martins", "warning": "guarde esta chave agora: ela não será exibida novamente"}}, e422}},
	{Method: "DELETE", Path: "/api-keys/{keyId}", Tag: "Chaves de API", Summary: "Revogar chave", Scope: "keys:write",
		Params: []docParam{{Name: "keyId", In: "path", Required: true, Example: 3}}, Responses: []docResp{{200, "OK", map[string]any{"revoked": true}}, e404}},

	// ---------- Usuários ----------
	{Method: "GET", Path: "/users", Tag: "Usuários", Summary: "Listar usuários", Scope: "admin",
		Responses: []docResp{{200, "OK", map[string]any{"data": []any{map[string]any{"id": 1, "name": "Ana Martins", "email": "ana@wosch.com.br", "role": "admin", "active": true, "last_login_at": "2026-11-25T13:00:00Z", "created_at": "2026-11-01T10:00:00Z", "api_keys": 2}}}}}},
	{Method: "POST", Path: "/users", Tag: "Usuários", Summary: "Criar usuário", Scope: "admin", Desc: "role: admin (tudo), operator (tudo menos usuários/auditoria), viewer (somente leitura).",
		Body: map[string]any{"name": "Bruno Silva", "email": "bruno@wosch.com.br", "password": "senha-forte-123", "role": "operator"}, Responses: []docResp{{201, "Criado", map[string]any{"id": 2, "name": "Bruno Silva", "email": "bruno@wosch.com.br", "role": "operator"}}, e422}},
	{Method: "PATCH", Path: "/users/{userId}", Tag: "Usuários", Summary: "Alterar usuário", Scope: "admin",
		Params: []docParam{{Name: "userId", In: "path", Required: true, Example: 2}}, Body: map[string]any{"role": "viewer", "active": true}, Responses: []docResp{{200, "OK", map[string]any{"updated": true}}}},

	// ---------- Logs ----------
	{Method: "GET", Path: "/logs/api", Tag: "Logs", Summary: "Logs de requisições", Scope: "logs:read",
		Params: []docParam{{Name: "instance_id", In: "query", Desc: "Filtrar por instância"}, {Name: "api_key_id", In: "query", Desc: "Filtrar por chave"},
			{Name: "status", In: "query", Desc: "2xx, 4xx, 5xx ou error"}, {Name: "method", In: "query", Desc: "GET, POST..."}, limP(50, 500), curP},
		Responses: []docResp{{200, "OK", map[string]any{"data": []any{map[string]any{"id": 77120, "created_at": "2026-11-25T14:35:00Z", "method": "POST", "route": "/api/v1/instances/{id}/messages/{type}",
			"path": "/api/v1/instances/1/messages/text", "status": 200, "latency_ms": 2380, "api_key_id": 3, "api_key_name": "Integração CRM", "api_key_prefix": "wsk_8fKq2mZp",
			"user_id": 1, "user_name": "Ana Martins", "instance_id": 1, "ip": "177.10.20.30", "request": `{"to":"5541988887777","text":"Olá!"}`, "error": nil}}, "next_cursor": nil}}}},
	{Method: "GET", Path: "/logs/events", Tag: "Logs", Summary: "Eventos das instâncias", Scope: "logs:read", Desc: "Conexão, pareamento, history sync, falhas de envio e unificação de identidade LID.",
		Params:    []docParam{{Name: "instance_id", In: "query"}, {Name: "level", In: "query", Desc: "info, warn ou error"}, {Name: "type", In: "query", Desc: "connection, pairing, history, sync, send, identity"}, limP(50, 500), curP},
		Responses: []docResp{{200, "OK", map[string]any{"data": []any{map[string]any{"id": 501, "created_at": "2026-11-25T13:03:00Z", "instance_id": 1, "instance_name": "Comercial", "level": "info", "type": "history", "message": "history sync INITIAL_BOOTSTRAP: 312 chats, 18420 mensagens, 290 mapeamentos LID", "data": map[string]any{"progress": 35}}}, "next_cursor": nil}}}},
	{Method: "GET", Path: "/logs/webhooks", Tag: "Logs", Summary: "Entregas de webhook", Scope: "logs:read",
		Params:    []docParam{{Name: "instance_id", In: "query"}, {Name: "status", In: "query", Desc: "error = só falhas"}, limP(50, 500), curP},
		Responses: []docResp{{200, "OK", map[string]any{"data": []any{map[string]any{"id": 9001, "created_at": "2026-11-25T14:35:03Z", "instance_id": 1, "event": "messages.upsert", "url": "https://seu-sistema.com/webhooks/whatsapp", "status_code": 200, "attempt": 1, "latency_ms": 98, "error": nil}}, "next_cursor": nil}}}},
	{Method: "GET", Path: "/logs/audit", Tag: "Logs", Summary: "Auditoria", Scope: "admin", Desc: "Quem fez o quê: logins, chaves geradas/revogadas, instâncias criadas, alteradas, conectadas e excluídas.",
		Responses: []docResp{{200, "OK", map[string]any{"data": []any{map[string]any{"id": 40, "created_at": "2026-11-25T10:00:00Z", "action": "api_key.create", "target": "api_key:3", "data": map[string]any{"name": "Integração CRM"}, "ip": "177.10.20.30", "user_name": "Ana Martins", "api_key_name": nil}}, "next_cursor": nil}}}},
	{Method: "GET", Path: "/stats", Tag: "Logs", Summary: "Indicadores gerais",
		Responses: []docResp{{200, "OK", map[string]any{"instances": map[string]any{"total": 112, "by_status": map[string]int{"connected": 104, "reconnecting": 2, "logged_out": 6}}, "sends_today": map[string]any{"sent": 18240, "failed": 31, "queued": 412}, "api_24h": map[string]any{"requests": 220410, "errors": 380, "p95_latency_ms": 41}, "messages_today": 402331}}}},
}

var pathParamRe = regexp.MustCompile(`\{(\w+)\}`)

// OpenAPI monta o documento OpenAPI 3.1 a partir de docRoutes.
func OpenAPI(publicURL string) map[string]any {
	paths := map[string]any{}
	for _, rt := range docRoutes {
		op := map[string]any{"tags": []string{rt.Tag}, "summary": rt.Summary, "operationId": opID(rt)}
		if rt.Desc != "" {
			op["description"] = rt.Desc
		}
		if rt.Scope != "" {
			op["x-scope"] = rt.Scope
		}
		if rt.Path == "/auth/login" {
			op["security"] = []any{}
		}
		params := []any{}
		for _, p := range rt.Params {
			pm := map[string]any{"name": p.Name, "in": p.In, "required": p.Required || p.In == "path", "schema": inferSchema(p.Example)}
			if p.Desc != "" {
				pm["description"] = p.Desc
			}
			if p.Example != nil {
				pm["example"] = p.Example
			}
			params = append(params, pm)
		}
		if len(params) > 0 {
			op["parameters"] = params
		}
		if rt.Body != nil {
			op["requestBody"] = map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": inferSchema(rt.Body), "example": rt.Body}}}
		}
		responses := map[string]any{}
		for _, r := range rt.Responses {
			key := strconv.Itoa(r.Code)
			if _, exists := responses[key]; exists {
				// segundo exemplo do mesmo status vira examples múltiplos
				ex := responses[key].(map[string]any)
				content := ex["content"].(map[string]any)["application/json"].(map[string]any)
				examples, _ := content["examples"].(map[string]any)
				if examples == nil {
					examples = map[string]any{"padrao": map[string]any{"summary": ex["description"], "value": content["example"]}}
					delete(content, "example")
				}
				examples["alt"+strconv.Itoa(len(examples))] = map[string]any{"summary": r.Desc, "value": r.Example}
				content["examples"] = examples
				continue
			}
			resp := map[string]any{"description": r.Desc}
			if r.Example != nil {
				ct := "application/json"
				if _, isStr := r.Example.(string); isStr {
					ct = "text/csv"
				}
				resp["content"] = map[string]any{ct: map[string]any{"schema": inferSchema(r.Example), "example": r.Example}}
			}
			responses[key] = resp
		}
		op["responses"] = responses
		item, _ := paths[rt.Path].(map[string]any)
		if item == nil {
			item = map[string]any{}
		}
		item[strings.ToLower(rt.Method)] = op
		paths[rt.Path] = item
	}
	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{"title": "Wosch WA API", "version": "1.0.0",
			"description": "API própria de WhatsApp multi-instância. Autentique com o header X-API-Key: wsk_... (ou Authorization: Bearer). " +
				"Paginação por cursor (next_cursor). Eventos em tempo real por webhook (assinado com HMAC-SHA256 em X-Wosch-Signature) ou WebSocket em /api/v1/ws?token=...&instance_id=1."},
		"servers":    []any{map[string]any{"url": strings.TrimRight(publicURL, "/") + "/api/v1"}},
		"tags":       tagDocs,
		"security":   []any{map[string]any{"ApiKeyAuth": []any{}}, map[string]any{"BearerAuth": []any{}}},
		"paths":      paths,
		"components": map[string]any{"securitySchemes": map[string]any{"ApiKeyAuth": map[string]any{"type": "apiKey", "in": "header", "name": "X-API-Key"}, "BearerAuth": map[string]any{"type": "http", "scheme": "bearer"}}},
		"x-webhook-events": map[string]any{
			"connection":         "Mudança de status da instância (connected, reconnecting, logged_out, banned...)",
			"qr":                 "Novo QR code / código de pareamento",
			"messages.upsert":    "Mensagens novas (recebidas, enviadas e vindas do histórico)",
			"messages.status":    "Entregue / lida / reproduzida",
			"chats.upsert":       "Conversas criadas ou atualizadas pelo histórico",
			"contacts.upsert":    "Contatos novos ou atualizados",
			"lid.mapping":        "Número descoberto para um LID",
			"labels.edit":        "Etiqueta criada/alterada (Business)",
			"labels.association": "Etiqueta aplicada/removida de um chat",
			"groups.upsert":      "Grupo e participantes atualizados",
			"history.progress":   "Progresso do history sync",
			"call":               "Ligação recebida (e se foi rejeitada)",
		},
	}
}

func opID(rt docRoute) string {
	p := pathParamRe.ReplaceAllString(rt.Path, "by_$1")
	p = strings.NewReplacer("/", "_", "-", "_", ".", "_").Replace(strings.Trim(p, "/"))
	return strings.ToLower(rt.Method) + "_" + p
}

func inferSchema(v any) map[string]any {
	switch t := v.(type) {
	case nil:
		return map[string]any{}
	case string:
		return map[string]any{"type": "string"}
	case bool:
		return map[string]any{"type": "boolean"}
	case int, int64, int32:
		return map[string]any{"type": "integer"}
	case float64, float32:
		return map[string]any{"type": "number"}
	case []string:
		return map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	case []int:
		return map[string]any{"type": "array", "items": map[string]any{"type": "integer"}}
	case []any:
		if len(t) > 0 {
			return map[string]any{"type": "array", "items": inferSchema(t[0])}
		}
		return map[string]any{"type": "array"}
	case map[string]any:
		props := map[string]any{}
		for k, val := range t {
			props[k] = inferSchema(val)
		}
		return map[string]any{"type": "object", "properties": props}
	case map[string]int:
		return map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "integer"}}
	}
	return map[string]any{}
}
