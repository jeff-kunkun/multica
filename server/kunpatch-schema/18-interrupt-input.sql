-- Patch-owned input receipts; official issue supplements stay untouched.
CREATE TABLE IF NOT EXISTS kun_run_input_capability (
 task_id uuid PRIMARY KEY,
 expires_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS kun_run_input (
 id uuid PRIMARY KEY,
 task_id uuid NOT NULL,
 author_id uuid NOT NULL,
 client_request_id uuid NOT NULL,
 mode text NOT NULL CHECK (mode IN ('supplement','interrupt')),
 content text NOT NULL,
 status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','delivering','delivered','failed')),
 failure_reason text,
 created_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(task_id,author_id,client_request_id)
);
CREATE INDEX CONCURRENTLY IF NOT EXISTS kun_run_input_pending ON kun_run_input(task_id,created_at,id) WHERE status='pending';
