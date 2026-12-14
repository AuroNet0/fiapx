-- =============================================================================
-- FIAP X - Script de criação do banco (PostgreSQL)
--
-- Executado automaticamente pelo container do Postgres na primeira
-- inicialização (volume vazio), via /docker-entrypoint-initdb.d.
-- Para recriar do zero: make reset && make up
-- =============================================================================

BEGIN;

-- gen_random_uuid()
CREATE EXTENSION IF NOT EXISTS pgcrypto;

-- Usuários da aplicação (RF03). A senha é guardada apenas como hash bcrypt.
CREATE TABLE users (
    id            uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    email         text        NOT NULL UNIQUE,
    password_hash text        NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now()
);

-- Vídeos enviados e o estado do processamento (RF04).
-- Fluxo: PENDENTE -> PROCESSANDO -> CONCLUIDO | ERRO
CREATE TABLE videos (
    id            uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    original_name text        NOT NULL,
    status        text        NOT NULL DEFAULT 'PENDENTE'
                              CONSTRAINT videos_status_check
                              CHECK (status IN ('PENDENTE', 'PROCESSANDO', 'CONCLUIDO', 'ERRO')),
    frame_count   integer     NOT NULL DEFAULT 0 CHECK (frame_count >= 0),
    zip_path      text,
    error_message text,
    attempts      integer     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);

-- Listagem dos vídeos de um usuário, do mais recente para o mais antigo.
CREATE INDEX idx_videos_user_created_at ON videos (user_id, created_at DESC);

COMMIT;
