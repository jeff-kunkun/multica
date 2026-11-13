-- Existing kun migration 566 used these exact progress columns/tables.
-- No goal/title-lock columns or official migration numbers are introduced.
ALTER TABLE issue
    ADD COLUMN IF NOT EXISTS progress_text TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS progress_source TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS progress_tone TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS progress_author_type TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS progress_author_id UUID,
    ADD COLUMN IF NOT EXISTS progress_updated_at TIMESTAMPTZ;
ALTER TABLE chat_session
    ADD COLUMN IF NOT EXISTS progress_text TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS progress_source TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS progress_tone TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS progress_author_type TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS progress_author_id UUID,
    ADD COLUMN IF NOT EXISTS progress_updated_at TIMESTAMPTZ;
CREATE TABLE IF NOT EXISTS issue_progress (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id UUID NOT NULL,
    issue_id UUID NOT NULL,
    text TEXT NOT NULL,
    source TEXT NOT NULL,
    tone TEXT NOT NULL DEFAULT '',
    author_type TEXT NOT NULL,
    author_id UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS chat_session_progress (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id UUID NOT NULL,
    chat_session_id UUID NOT NULL,
    text TEXT NOT NULL,
    source TEXT NOT NULL,
    tone TEXT NOT NULL DEFAULT '',
    author_type TEXT NOT NULL,
    author_id UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX CONCURRENTLY IF NOT EXISTS issue_progress_issue_created_idx ON issue_progress (issue_id, created_at DESC);
CREATE INDEX CONCURRENTLY IF NOT EXISTS chat_session_progress_session_created_idx ON chat_session_progress (chat_session_id, created_at DESC);
