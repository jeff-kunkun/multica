-- legacy kun table whose name collides with official 661_chat_task_supplement; rows kept
ALTER TABLE chat_task_supplement RENAME TO kun_legacy_chat_task_supplement;
ALTER INDEX chat_task_supplement_followup_idx RENAME TO kun_legacy_cts_followup_idx;
ALTER INDEX chat_task_supplement_task_idx RENAME TO kun_legacy_cts_task_idx;
ALTER INDEX chat_task_supplement_workspace_idx RENAME TO kun_legacy_cts_workspace_idx;
ALTER TABLE kun_legacy_chat_task_supplement RENAME CONSTRAINT chat_task_supplement_status_check TO kun_legacy_cts_status_check;
ALTER INDEX chat_task_supplement_pkey RENAME TO kun_legacy_cts_pkey;
-- kun-only issue.origin_type value 'issue_draft' violates the official CHECK (668); keep the old values aside
CREATE TABLE kun_legacy_issue_origin AS SELECT id AS issue_id, origin_type, origin_id FROM issue WHERE origin_type = 'issue_draft';
UPDATE issue SET origin_type = NULL, origin_id = NULL WHERE origin_type = 'issue_draft';
