-- App table matches the existing kun ciphertext format; no foreign keys.
CREATE TABLE IF NOT EXISTS github_app_credential (
 id BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id), app_id BIGINT NOT NULL,
 slug TEXT NOT NULL, name TEXT NOT NULL, html_url TEXT NOT NULL, manage_url TEXT NOT NULL,
 client_id TEXT NOT NULL DEFAULT '', private_key BYTEA NOT NULL, webhook_secret BYTEA NOT NULL,
 client_secret BYTEA NOT NULL, created_by UUID, workspace_id UUID,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- Separate bindings retain official instance-wide vcs_connection upsert semantics.
CREATE TABLE IF NOT EXISTS kun_repo_connection (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(), workspace_id UUID NOT NULL,
 repo_key TEXT NOT NULL, repo_url TEXT NOT NULL, provider TEXT NOT NULL,
 instance_url TEXT NOT NULL, access_token BYTEA NOT NULL,
 connected_by UUID, last_lookup_ok BOOLEAN, last_lookup_at TIMESTAMPTZ,
 UNIQUE(workspace_id,repo_key)
);
