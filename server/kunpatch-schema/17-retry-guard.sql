-- Same column/default as the retained kun agent setting. No numbered migration.
ALTER TABLE agent ADD COLUMN IF NOT EXISTS auto_retry_enabled boolean NOT NULL DEFAULT true;
