package handler

import (
	"net/http"
	"testing"

	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/pkg/dbid"
)

func TestKunInputClaimAndAckStayOnExactRun(t *testing.T) {
	t.Setenv("MULTICA_KUN_INTERRUPT_INPUT", "1")
	f := newSupplementFixture(t, "claude", "running", true)
	dbfx.Cleanup(t, `DELETE FROM kun_run_input WHERE task_id=$1`, f.taskID)
	dbfx.Cleanup(t, `DELETE FROM kun_run_input_capability WHERE task_id=$1`, f.taskID)
	claim := func(task string) map[string]string {
		req := withURLParam(newOwnerDaemonRequest(http.MethodPost, "/claim", nil), "taskId", task)
		var result map[string]string
		testutil.Call(t, testHandler.KunClaimRunInput, req).Want(200).JSON(&result)
		return result
	}
	if got := claim(f.taskID); got["id"] != "" {
		t.Fatal(got)
	}
	create := func(content string) map[string]string {
		req := withURLParams(newRequest(http.MethodPost, "/api/issues/"+f.issueID+"/tasks/"+f.taskID+"/kun-input", map[string]string{"content": content, "mode": "interrupt", "client_request_id": uuidToString(dbid.NewV7())}), "id", f.issueID, "taskId", f.taskID)
		var result map[string]string
		testutil.Call(t, testHandler.KunCreateRunInput, req).Want(201).JSON(&result)
		return result
	}
	first, second := create("first"), create("second")
	if got := claim(f.taskID); got["id"] != first["id"] || got["content"] != "first" {
		t.Fatal(got)
	}
	if got := claim(f.taskID); got["id"] != "" {
		t.Fatal("claimed concurrently", got)
	}
	other := newSupplementFixture(t, "codex", "running", true)
	req := withURLParam(newOwnerDaemonRequest(http.MethodPost, "/ack", map[string]any{"id": first["id"], "delivered": true}), "taskId", other.taskID)
	testutil.Call(t, testHandler.KunAckRunInput, req).Want(409)
	req = withURLParam(newOwnerDaemonRequest(http.MethodPost, "/ack", map[string]any{"id": first["id"], "delivered": true}), "taskId", f.taskID)
	testutil.Call(t, testHandler.KunAckRunInput, req).Want(200)
	if got := claim(f.taskID); got["id"] != second["id"] {
		t.Fatal(got)
	}
	req = withURLParam(newOwnerDaemonRequest(http.MethodPost, "/ack", map[string]any{"id": second["id"], "delivered": false}), "taskId", f.taskID)
	testutil.Call(t, testHandler.KunAckRunInput, req).Want(200)
	if n := dbfx.Count(t, `SELECT count(*) FROM kun_run_input WHERE id=$1 AND status='failed'`, second["id"]); n != 1 {
		t.Fatal("failed delivery not recorded")
	}
	dbfx.Exec(t, `UPDATE agent_task_queue SET status='completed' WHERE id=$1`, f.taskID)
	if got := claim(f.taskID); got["id"] != "" {
		t.Fatal("claimed terminal run", got)
	}
}

func TestKunChatInputRejectsMalformedTask(t *testing.T) {
	if testHandler == nil {
		t.Skip("database unavailable")
	}
	t.Setenv("MULTICA_KUN_INTERRUPT_INPUT", "1")
	_, chat, _, _ := setupDirectChatSession(t, t.Context(), "kun bad task")
	req := withChatTestWorkspaceCtx(t, withURLParams(newRequest(http.MethodPost, "/api/chat-sessions/"+chat+"/tasks/bad/kun-input", nil), "id", chat, "taskId", "bad"))
	testutil.Call(t, testHandler.KunCreateRunInput, req).Want(400)
}
