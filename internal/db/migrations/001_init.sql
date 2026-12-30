-- Wosch WA — schema inicial
-- Regras: toda consulta começa por instance_id; mensagens e logs particionados por mês;
-- paginação sempre por keyset (nunca OFFSET).

CREATE TABLE users (
  id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  name           text NOT NULL,
  email          text NOT NULL UNIQUE,
  password_hash  text NOT NULL,
  role           text NOT NULL DEFAULT 'operator' CHECK (role IN ('admin','operator','viewer')),
  active         boolean NOT NULL DEFAULT true,
  last_login_at  timestamptz,
  created_at     timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE user_sessions (
  token_hash  bytea PRIMARY KEY,
  user_id     bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  ip          text,
  user_agent  text,
  expires_at  timestamptz NOT NULL,
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ON user_sessions (user_id);

CREATE TABLE api_keys (
  id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  name          text NOT NULL,
  prefix        text NOT NULL,               -- primeiros caracteres, exibidos no painel
  key_hash      bytea NOT NULL UNIQUE,       -- sha256 da chave completa (a chave nunca é salva)
  scopes        text[] NOT NULL DEFAULT '{*}',
  instance_ids  int[],                       -- NULL = todas as instâncias
  created_by    bigint NOT NULL REFERENCES users(id),
  last_used_at  timestamptz,
  last_used_ip  text,
  expires_at    timestamptz,
  revoked_at    timestamptz,
  revoked_by    bigint REFERENCES users(id),
  created_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE instances (
  id            int GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  name          text NOT NULL,
  phone         text,
  wa_jid        text UNIQUE,
  wa_lid        text,
  push_name     text,
  business_name text,
  platform      text,
  status        text NOT NULL DEFAULT 'disconnected',
  status_reason text,
  history_days  smallint NOT NULL DEFAULT 180,
  settings      jsonb NOT NULL DEFAULT '{}',
  proxy_url     text,
  worker_id     text,
  lease_until   timestamptz,
  desired_on    boolean NOT NULL DEFAULT false,  -- engine deve manter conectada
  created_by    bigint REFERENCES users(id),
  connected_at  timestamptz,
  last_seen_at  timestamptz,
  created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ON instances (desired_on, lease_until);

-- Identidade: o LID é estável, o número é atributo que pode chegar depois
CREATE TABLE lid_map (
  instance_id int  NOT NULL,
  lid         text NOT NULL,
  pn          text NOT NULL,
  source      smallint NOT NULL,   -- 1 agenda, 2 history, 3 msg alt, 4 grupo, 5 consulta ativa, 6 pareamento
  first_seen  timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (instance_id, lid)
);
CREATE INDEX ON lid_map (instance_id, pn);

CREATE TABLE contacts (
  id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  instance_id      int NOT NULL,
  jid              text NOT NULL,     -- JID canônico (número se conhecido, senão LID)
  lid              text,
  phone            text,
  phone_masked     text,
  phone_source     smallint,
  saved_name       text,
  push_name        text,
  business_name    text,
  username         text,
  in_address_book  boolean NOT NULL DEFAULT false,
  updated_at       timestamptz NOT NULL DEFAULT now(),
  UNIQUE (instance_id, jid)
) WITH (fillfactor = 90);
CREATE UNIQUE INDEX ON contacts (instance_id, lid) WHERE lid IS NOT NULL;
CREATE INDEX ON contacts (instance_id, phone) WHERE phone IS NOT NULL;
CREATE INDEX ON contacts (instance_id, id);

CREATE TABLE chats (
  id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  instance_id      int NOT NULL,
  jid              text NOT NULL,     -- JID canônico
  lid              text,
  phone            text,
  kind             smallint NOT NULL, -- 1 privado, 2 grupo, 3 canal, 4 broadcast
  name             text,
  last_message_ts  timestamptz,
  last_preview     text,
  unread_count     int NOT NULL DEFAULT 0,
  archived         boolean NOT NULL DEFAULT false,
  pinned           boolean NOT NULL DEFAULT false,
  muted_until      timestamptz,
  participants     int,
  updated_at       timestamptz NOT NULL DEFAULT now(),
  UNIQUE (instance_id, jid)
) WITH (fillfactor = 85);
CREATE INDEX ON chats (instance_id, last_message_ts DESC NULLS LAST, id DESC);

-- Qualquer JID (lid ou número) aponta para o mesmo chat: sem chats duplicados
CREATE TABLE chat_aliases (
  instance_id int    NOT NULL,
  jid         text   NOT NULL,
  chat_id     bigint NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
  PRIMARY KEY (instance_id, jid)
);
CREATE INDEX ON chat_aliases (chat_id);

CREATE TABLE group_participants (
  chat_id      bigint NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
  jid          text NOT NULL,
  lid          text,
  phone        text,
  phone_masked text,
  role         smallint NOT NULL DEFAULT 0, -- 0 membro, 1 admin, 2 superadmin
  PRIMARY KEY (chat_id, jid)
);

CREATE TABLE labels (
  id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  instance_id  int NOT NULL,
  wa_label_id  text NOT NULL,
  name         text NOT NULL,
  color        smallint,
  deleted      boolean NOT NULL DEFAULT false,
  UNIQUE (instance_id, wa_label_id)
);

CREATE TABLE chat_labels (
  instance_id int    NOT NULL,
  label_id    bigint NOT NULL REFERENCES labels(id) ON DELETE CASCADE,
  chat_id     bigint NOT NULL REFERENCES chats(id) ON DELETE CASCADE,
  PRIMARY KEY (instance_id, label_id, chat_id)
);
CREATE INDEX ON chat_labels (instance_id, chat_id);

CREATE TABLE messages (
  id           bigint GENERATED ALWAYS AS IDENTITY,
  instance_id  int NOT NULL,
  chat_id      bigint NOT NULL,
  sender_jid   text,
  sender_phone text,
  wa_id        text NOT NULL,
  from_me      boolean NOT NULL,
  ts           timestamptz NOT NULL,
  type         text NOT NULL,
  body         text,
  media        jsonb,             -- mimetype, tamanho, nome, chaves para download sob demanda
  quoted_wa_id text,
  status       smallint,          -- só from_me: 1 enviado, 2 entregue, 3 lido, 4 reproduzido
  edited       boolean NOT NULL DEFAULT false,
  deleted      boolean NOT NULL DEFAULT false,
  raw          bytea,
  PRIMARY KEY (id, ts)
) PARTITION BY RANGE (ts);
ALTER TABLE messages ALTER COLUMN raw SET COMPRESSION lz4;

CREATE UNIQUE INDEX messages_dedupe ON messages (instance_id, chat_id, wa_id, from_me, ts);
CREATE INDEX messages_chat_ts ON messages (instance_id, chat_id, ts DESC, id DESC);
CREATE INDEX messages_waid ON messages (instance_id, wa_id) INCLUDE (ts);
CREATE INDEX messages_inst_ts ON messages (instance_id, ts, id);
CREATE TABLE messages_default PARTITION OF messages DEFAULT;

CREATE TABLE send_jobs (
  id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  instance_id  int NOT NULL,
  api_key_id   bigint,
  user_id      bigint,
  to_jid       text NOT NULL,
  type         text NOT NULL,
  status       text NOT NULL DEFAULT 'queued',  -- queued, sent, failed
  wa_id        text,
  error        text,
  created_at   timestamptz NOT NULL DEFAULT now(),
  sent_at      timestamptz
);
CREATE INDEX ON send_jobs (instance_id, id DESC);

-- ===== Logs (particionados por mês, retenção configurável) =====
CREATE TABLE api_logs (
  id           bigint GENERATED ALWAYS AS IDENTITY,
  created_at   timestamptz NOT NULL DEFAULT now(),
  method       text NOT NULL,
  route        text NOT NULL,
  path         text NOT NULL,
  status       smallint NOT NULL,
  latency_ms   int NOT NULL,
  api_key_id   bigint,
  user_id      bigint,
  instance_id  int,
  ip           text,
  request      text,
  error        text,
  PRIMARY KEY (id, created_at)
) PARTITION BY RANGE (created_at);
CREATE INDEX ON api_logs (created_at DESC, id DESC);
CREATE INDEX ON api_logs (api_key_id, created_at DESC) WHERE api_key_id IS NOT NULL;
CREATE INDEX ON api_logs (instance_id, created_at DESC) WHERE instance_id IS NOT NULL;
CREATE TABLE api_logs_default PARTITION OF api_logs DEFAULT;

CREATE TABLE event_logs (
  id           bigint GENERATED ALWAYS AS IDENTITY,
  created_at   timestamptz NOT NULL DEFAULT now(),
  instance_id  int,
  level        text NOT NULL,     -- info, warn, error
  type         text NOT NULL,
  message      text NOT NULL,
  data         jsonb,
  PRIMARY KEY (id, created_at)
) PARTITION BY RANGE (created_at);
CREATE INDEX ON event_logs (created_at DESC, id DESC);
CREATE INDEX ON event_logs (instance_id, created_at DESC);
CREATE TABLE event_logs_default PARTITION OF event_logs DEFAULT;

CREATE TABLE webhook_logs (
  id           bigint GENERATED ALWAYS AS IDENTITY,
  created_at   timestamptz NOT NULL DEFAULT now(),
  instance_id  int NOT NULL,
  event        text NOT NULL,
  url          text NOT NULL,
  status_code  int,
  attempt      smallint NOT NULL,
  latency_ms   int,
  error        text,
  PRIMARY KEY (id, created_at)
) PARTITION BY RANGE (created_at);
CREATE INDEX ON webhook_logs (instance_id, created_at DESC);
CREATE INDEX ON webhook_logs (created_at DESC, id DESC);
CREATE TABLE webhook_logs_default PARTITION OF webhook_logs DEFAULT;

CREATE TABLE audit_logs (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  created_at  timestamptz NOT NULL DEFAULT now(),
  user_id     bigint,
  api_key_id  bigint,
  action      text NOT NULL,
  target      text,
  data        jsonb,
  ip          text
);
CREATE INDEX ON audit_logs (created_at DESC);
