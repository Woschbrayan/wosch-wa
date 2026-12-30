-- Índices para saber, sem varrer mensagens, se um contato tem interação:
-- está na agenda, participa de um grupo seu ou tem conversa privada com atividade.
CREATE INDEX IF NOT EXISTS group_participants_jid ON group_participants (jid);
CREATE INDEX IF NOT EXISTS group_participants_lid ON group_participants (lid) WHERE lid IS NOT NULL;
