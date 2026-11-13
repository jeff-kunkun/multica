-- Patch 01-password-login. Same shape as the kun fork's migrations 471, 472
-- and 635; a database that already ran those is left untouched.

-- Password credentials for self-host username/password signup. The env
-- bootstrap account (MULTICA_PASSWORD_AUTH_*) is not stored here. The
-- cascade keeps the fork's shape: deleting a user frees the username.
CREATE TABLE IF NOT EXISTS user_password_credential (
    user_id UUID PRIMARY KEY REFERENCES "user"(id) ON DELETE CASCADE,
    username TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT user_password_credential_username_key UNIQUE (username)
);

-- Consumed TOTP steps of the shared team 2FA code; the key rejects replay
-- after restart or on another replica.
CREATE TABLE IF NOT EXISTS signup_totp_used_step (
    secret_fingerprint BYTEA NOT NULL,
    step BIGINT NOT NULL,
    consumed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (secret_fingerprint, step)
);

-- One row per password reset: 'self' is forgot-password with the team 2FA
-- code, 'admin' a workspace owner/admin issuing a temporary password. No
-- foreign keys: an audit row outlives the user and workspace it names.
CREATE TABLE IF NOT EXISTS password_reset_audit (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL,
    method TEXT NOT NULL CHECK (method IN ('self', 'admin')),
    actor_user_id UUID,
    workspace_id UUID,
    client_ip TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_password_reset_audit_user
    ON password_reset_audit (user_id, created_at DESC);
