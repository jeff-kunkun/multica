package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/multica-ai/multica/server/internal/testutil"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

func TestKunBlockAttributionWritesAtomically(t *testing.T) {
	if testHandler == nil {
		t.Skip("database unavailable")
	}
	t.Setenv("MULTICA_KUN_RETRY_GUARD", "1")
	id := dbfx.Issue(t, "Kun blocked")
	issue, err := testHandler.Queries.GetIssue(context.Background(), parseUUID(id))
	if err != nil {
		t.Fatal(err)
	}
	params := db.UpdateIssueParams{ID: issue.ID, Status: pgtype.Text{String: "blocked", Valid: true}, AssigneeType: issue.AssigneeType, AssigneeID: issue.AssigneeID}
	if _, ok := testHandler.kunGuardBlock(httptest.NewRecorder(), newRequest("PATCH", "/", nil), issue, params, KunBlockFields{}, "agent"); ok {
		t.Fatal("agent blocked without explanation")
	}
	kind, action := "permission", "Grant repository access"
	req, ok := testHandler.kunGuardBlock(httptest.NewRecorder(), newRequest("PATCH", "/", nil), issue, params, KunBlockFields{BlockKind: &kind, BlockAction: &action}, "agent")
	if !ok {
		t.Fatal("valid note rejected")
	}
	updated, _, err := testHandler.updateIssueWithStatusGuard(req.Context(), issue.WorkspaceID, "blocked", params, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var stored string
	dbfx.QueryRow(t, `SELECT metadata->>'close.block_action' FROM issue WHERE id=$1`, id).Scan(&stored)
	if updated.Status != "blocked" || stored != action {
		t.Fatalf("status=%s note=%s", updated.Status, stored)
	}
}

func TestKunRelatedStopRoutesAndRetrySetting(t *testing.T) {
	if testHandler == nil {
		t.Skip("database unavailable")
	}
	t.Setenv("MULTICA_KUN_RETRY_GUARD", "1")
	a := dbfx.Agent(t, "Kun stop owner", testRuntimeID)
	root := dbfx.Issue(t, "Kun root")
	child := dbfx.Issue(t, "Kun child", testutil.Cols{"parent_issue_id": root})
	rootTask := dbfx.Task(t, a, testutil.Cols{"runtime_id": testRuntimeID, "issue_id": root, "status": "running"})
	childTask := dbfx.Task(t, a, testutil.Cols{"runtime_id": testRuntimeID, "issue_id": child})
	testutil.Call(t, testHandler.kunStopWork, withURLParam(newRequest(http.MethodPost, "/", map[string]bool{"related": true}), "id", root)).Want(200)
	for _, id := range []string{rootTask, childTask} {
		var status string
		dbfx.QueryRow(t, `SELECT status FROM agent_task_queue WHERE id=$1`, id).Scan(&status)
		if status != "cancelled" {
			t.Errorf("%s: %s", id, status)
		}
	}
	testutil.Call(t, testHandler.kunAgentRetry, withURLParam(newRequest(http.MethodPatch, "/", map[string]bool{"auto_retry_enabled": false}), "agentId", a)).Want(200)
	var enabled bool
	dbfx.QueryRow(t, `SELECT auto_retry_enabled FROM agent WHERE id=$1`, a).Scan(&enabled)
	if enabled {
		t.Fatal("retry switch not persisted")
	}
	t.Setenv("MULTICA_KUN_RETRY_GUARD", "")
	testutil.Call(t, testHandler.kunAgentRetry, withURLParam(newRequest(http.MethodGet, "/", nil), "agentId", a)).Want(404)
}
