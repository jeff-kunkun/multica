package service

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/multica-ai/multica/server/internal/events"
	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/internal/util"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

func TestKunRetryGuardIntegration(t *testing.T) {
	t.Setenv("MULTICA_KUN_RETRY_GUARD", "1")
	pool := newResolveOriginatorPool(t)
	ctx := context.Background()
	ws, user, agentID, issueID := seedAttributionFixture(t, pool)
	fx := testutil.New(pool, ws, user)
	var runtimeID string
	fx.QueryRow(t, `SELECT runtime_id::text FROM agent WHERE id=$1`, agentID).Scan(&runtimeID)
	id := fx.Task(t, agentID, testutil.Cols{"runtime_id": runtimeID, "issue_id": issueID, "status": "running", "max_attempts": 5})
	svc := NewTaskService(db.New(pool), pool, nil, events.New())
	first, err := svc.FailTask(ctx, util.MustParseUUID(id), "permission denied opening output", "", "", "", "timeout", false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	var childID pgtype.UUID
	fx.QueryRow(t, `SELECT id FROM agent_task_queue WHERE parent_task_id=$1`, first.ID).Scan(&childID)
	fx.Cleanup(t, `DELETE FROM agent_task_queue WHERE parent_task_id=$1 OR id=$1`, childID)
	fx.Exec(t, `UPDATE agent_task_queue SET status='running' WHERE id=$1`, childID)
	second, err := svc.FailTask(ctx, childID, "permission denied opening output", "", "", "", "timeout", false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if n := fx.Count(t, `SELECT count(*) FROM agent_task_queue WHERE parent_task_id=$1`, second.ID); n != 0 {
		t.Fatalf("repeated failure created %d retries", n)
	}
	var status string
	fx.QueryRow(t, `SELECT status FROM issue WHERE id=$1`, issueID).Scan(&status)
	if status != "blocked" {
		t.Fatalf("status=%s", status)
	}
	retry, err := svc.MaybeRetryFailedTask(ctx, *second)
	if err != nil || retry != nil {
		t.Fatalf("orphan recovery revived stopped failure: %v %v", retry, err)
	}
	fx.Exec(t, `UPDATE agent SET auto_retry_enabled=false WHERE id=$1`, agentID)
	if allowed, _ := svc.KunRetryDecision(ctx, *first); allowed {
		t.Fatal("disabled agent retried")
	}
	t.Setenv("MULTICA_KUN_RETRY_GUARD", "")
	if allowed, _ := svc.KunRetryDecision(ctx, *second); !allowed {
		t.Fatal("disabled patch changed official policy")
	}
}

func TestKunFingerprintDistinguishesErrors(t *testing.T) {
	if kunFailureFingerprint("timeout", "EACCES 403") == kunFailureFingerprint("timeout", "EACCES 404") {
		t.Fatal("distinct error codes collapsed")
	}
	if kunFailureFingerprint("timeout", " Permission  denied ") != kunFailureFingerprint("timeout", "permission denied") {
		t.Fatal("whitespace changed fingerprint")
	}
}

func TestKunStopRunsSettlesAndFencesRecovery(t *testing.T) {
	t.Setenv("MULTICA_KUN_RETRY_GUARD", "1")
	pool := newResolveOriginatorPool(t)
	ctx := context.Background()
	ws, user, a, i := seedAttributionFixture(t, pool)
	fx := testutil.New(pool, ws, user)
	var runtime string
	fx.QueryRow(t, `SELECT runtime_id::text FROM agent WHERE id=$1`, a).Scan(&runtime)
	id := fx.Task(t, a, testutil.Cols{"runtime_id": runtime, "issue_id": i, "status": "running"})
	svc := NewTaskService(db.New(pool), pool, nil, events.New())
	tasks, err := svc.KunStopRuns(ctx, []pgtype.UUID{util.MustParseUUID(id)}, TaskCancellationActor{Type: "member", ID: util.MustParseUUID(user)})
	if err != nil || len(tasks) != 1 {
		t.Fatalf("cancel: %v %d", err, len(tasks))
	}
	got, err := svc.Queries.GetAgentTask(ctx, util.MustParseUUID(id))
	if err != nil || got.Status != "cancelled" {
		t.Fatalf("task: %v %v", got.Status, err)
	}
	if allowed, _ := svc.KunRetryDecision(ctx, got); allowed {
		t.Fatal("stopped task may retry")
	}
}
