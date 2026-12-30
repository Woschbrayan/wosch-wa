# Wosch WA

API própria de WhatsApp multi-instância (Go + whatsmeow + PostgreSQL + NATS JetStream), com painel e documentação embutidos.

## Rodar local

Requisitos: Go 1.27+ e PostgreSQL 16+. O NATS sobe embutido no processo.

```bash
createdb wosch_wa
cp .env.example .env        # ajuste ADMIN_PASSWORD
set -a && . ./.env && set +a
go build -o bin/wosch-wa ./cmd/server && ./bin/wosch-wa
```

- Painel: http://localhost:8090 (login com ADMIN_EMAIL / ADMIN_PASSWORD do `.env`)
- Documentação: http://localhost:8090/#/docs
- OpenAPI: http://localhost:8090/openapi.json
- Saúde: http://localhost:8090/healthz

Opcional: `ffmpeg` no PATH converte áudios para ogg/opus (áudio "gravado").

## Arquitetura

```
api ──cmd.<inst>.*──▶ engine (sessões whatsmeow, lease por instância)
 │                       │ evt.<inst>.<tipo>  (JetStream EVT, 7 dias)
 │◀──── WebSocket ───────┤
 │                       ├──▶ ingestor ──▶ Postgres (lote, ON CONFLICT, resolve LID↔número)
 └─send.<inst>──▶ fila ──┘    webhook  ──▶ URL do cliente (HMAC, retry exponencial)
```

- **Um binário, quatro papéis**: `ROLES=api,engine,ingestor,webhook`. Para escalar, rode vários processos com `NATS_URL` externo e papéis separados; cada engine assume até `WORKER_CAPACITY` instâncias por lease no Postgres.
- **Engine não grava mensagens**: publica eventos; o ingestor grava em lote. History sync grande não trava sessão nenhuma.
- **Envio**: fila JetStream por instância (`MaxAckPending=1`, ordem garantida) com rate limit, jitter, limite diário e simulação de digitação.
- **LID**: `lid_map` + `chat_aliases` garantem um chat por pessoa; quando o número aparece depois, os chats são unidos automaticamente.

## Banco

- `messages`, `api_logs`, `event_logs`, `webhook_logs` particionadas por mês (criadas automaticamente 13 meses para trás e 3 para frente).
- Paginação sempre por cursor (keyset), nunca OFFSET.
- Retenção de logs: `LOG_RETENTION_MONTHS` (DROP de partição, instantâneo).

## Produção

Veja `deploy/docker-compose.yml`. Coloque PgBouncer na frente do Postgres e TLS (Caddy/Nginx) na frente da API.

> Aviso: o uso de clientes não oficiais viola os Termos do WhatsApp e pode levar ao banimento de números. Use limites conservadores e listas com opt-in.
