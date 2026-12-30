-- Menções (JIDs citados com @ na mensagem) e cache de fotos de perfil.
ALTER TABLE messages ADD COLUMN mentions text[];

-- Cache das fotos: a URL do WhatsApp expira, então guardamos e renovamos a cada 12h.
-- url NULL + checked_at = "não tem foto / privada" (evita consultar de novo toda hora).
CREATE TABLE avatars (
  instance_id int  NOT NULL,
  jid         text NOT NULL,
  url         text,
  picture_id  text,
  checked_at  timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (instance_id, jid)
);

CREATE INDEX ON chats (instance_id, id) WHERE archived;
CREATE INDEX ON chats (instance_id, id) WHERE pinned;
