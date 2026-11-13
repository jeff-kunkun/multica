package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/multica-ai/multica/server/internal/issuestatus"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

var kunFingerprintUUID = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
var kunFingerprintSpace = regexp.MustCompile(`\s+`)
var kunDeterministic = regexp.MustCompile(`(?i)(replay|already exists|permission denied|access denied|eacces|enospc|no space left|read-only file system|disk full)`)

func kunFailureFingerprint(reason, text string) string {
	text = kunFingerprintSpace.ReplaceAllString(kunFingerprintUUID.ReplaceAllString(strings.ToLower(strings.TrimSpace(text)), "<uuid>"), " ")
	sum := sha256.Sum256([]byte(reason + "\x00" + text))
	return hex.EncodeToString(sum[:])[:24]
}

// KunRetryDecision shares one guard between the failure path and orphan recovery.
// Official retry budgets remain authoritative; this guard can only stop retries.
func (s *TaskService) KunRetryDecision(ctx context.Context, task db.AgentTaskQueue) (allowed, repeated bool) {
	if os.Getenv("MULTICA_KUN_RETRY_GUARD") != "1" {
		return true, false
	}
	var meta struct {
		WorkStopped bool `json:"work_stopped"`
	}
	_ = json.Unmarshal(task.Context, &meta)
	if meta.WorkStopped {
		return false, false
	}
	if s.TxStarter == nil {
		return false, false
	}
	tx, err := s.TxStarter.Begin(ctx)
	if err != nil {
		return false, false
	}
	defer tx.Rollback(ctx)
	var enabled bool
	if err = tx.QueryRow(ctx, `SELECT auto_retry_enabled FROM agent WHERE id=$1`, task.AgentID).Scan(&enabled); err != nil || !enabled {
		return false, false
	}
	if !kunDeterministic.MatchString(task.Error.String) {
		return true, false
	}
	// Compare only the immediately preceding attempt for this agent/input. A
	// successful run or changed input breaks the sequence. Do not normalize all
	// numbers: distinct status codes and filenames must remain distinct errors.
	rows, err := tx.Query(ctx, `SELECT status, COALESCE(failure_reason,''), COALESCE(error,'') FROM agent_task_queue
 WHERE agent_id=$1 AND id<>$2 AND created_at <= $3
 AND issue_id IS NOT DISTINCT FROM $4 AND chat_session_id IS NOT DISTINCT FROM $5
 AND trigger_comment_id IS NOT DISTINCT FROM $6 AND chat_input_task_id IS NOT DISTINCT FROM $7
 ORDER BY created_at DESC, id DESC LIMIT 1`, task.AgentID, task.ID, task.CreatedAt, task.IssueID, task.ChatSessionID, task.TriggerCommentID, task.ChatInputTaskID)
	if err != nil {
		return false, false
	}
	defer rows.Close()
	if !rows.Next() {
		return rows.Err() == nil, false
	}
	var status, reason, text string
	if rows.Scan(&status, &reason, &text) != nil {
		return false, false
	}
	repeated = status == "failed" && kunFailureFingerprint(reason, text) == kunFailureFingerprint(task.FailureReason.String, task.Error.String)
	return !repeated, repeated
}

func (s *TaskService) kunNoteRepeatedFailure(ctx context.Context, task db.AgentTaskQueue, repeated bool) {
	if !repeated || !task.IssueID.Valid {
		return
	}
	issue, err := s.Queries.GetIssue(ctx, task.IssueID)
	if err != nil {
		return
	}
	effective := issuestatus.NewResolver(issue.WorkspaceID).Effective(ctx, s.Queries, issue.Status)
	if effective == issuestatus.Done || effective == issuestatus.Cancelled || effective == issuestatus.InReview {
		return
	}
	// The notice and attribution are committed together with the status change.
	err = s.runInTx(ctx, func(q *db.Queries) error {
		updated, err := q.UpdateIssueStatus(ctx, db.UpdateIssueStatusParams{ID: issue.ID, WorkspaceID: issue.WorkspaceID, Status: issuestatus.Blocked})
		if err != nil {
			return err
		}
		issue = updated
		for key, value := range map[string]string{"close.block_kind": "external", "close.block_action": "Fix the repeated failure shown in the run, then rerun manually."} {
			raw, _ := json.Marshal(value)
			if _, err := q.SetIssueMetadataKey(ctx, db.SetIssueMetadataKeyParams{ID: issue.ID, WorkspaceID: issue.WorkspaceID, Key: key, Value: raw}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return
	}
	s.broadcastIssueUpdated(ctx, issue, "")
	s.createAgentComment(ctx, issue.ID, task.AgentID, fmt.Sprintf("Automatic retry stopped: repeated deterministic failure (%s, fingerprint %s). Fix the cause shown in the run, then rerun manually.", task.FailureReason.String, kunFailureFingerprint(task.FailureReason.String, task.Error.String)), "system", task.TriggerCommentID, task.ID)
}
