-- O mesmo número pode estar pareado em mais de uma instância (aparelhos diferentes: 5541...:36, 5541...:37).
-- wa_jid deixa de ser único; a sessão passa a ser identificada pelo JID do aparelho (wa_device).
ALTER TABLE instances DROP CONSTRAINT IF EXISTS instances_wa_jid_key;
ALTER TABLE instances ADD COLUMN IF NOT EXISTS wa_device text UNIQUE;
CREATE INDEX IF NOT EXISTS instances_wa_jid ON instances (wa_jid);
