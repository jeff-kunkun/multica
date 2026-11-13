package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/pkg/dbid"
)

func TestKunRunInputDisabled(t *testing.T) {
	t.Setenv("MULTICA_KUN_INTERRUPT_INPUT", "")
	w := httptest.NewRecorder()
	testHandler.KunCreateRunInput(w, httptest.NewRequest("POST", "/", nil))
	if w.Code != 404 {
		t.Fatal(w.Code)
	}
}
func TestKunChatInputLifecycle(t *testing.T) {
	if testHandler == nil {
		t.Skip("database unavailable")
	}
	t.Setenv("MULTICA_KUN_INTERRUPT_INPUT", "1")
	ctx := context.Background()
	agentID, chatID, _, _ := setupDirectChatSession(t, ctx, "kun live input")
	taskID := sendDirectChat(t, ctx, agentID, chatID, "original")
	markTaskRunning(t, ctx, taskID)
	dbfx.Cleanup(t, `DELETE FROM kun_run_input WHERE task_id=$1`, taskID)
	dbfx.Cleanup(t, `DELETE FROM kun_run_input_capability WHERE task_id=$1`, taskID)
	path := "/api/chat-sessions/" + chatID + "/tasks/" + taskID + "/kun-input"
	requestID := uuidToString(dbid.NewV7())
	call := func(content string) *testutil.Response {
		return testutil.Call(t, testHandler.KunCreateRunInput, withChatTestWorkspaceCtx(t, withURLParams(newRequest(http.MethodPost, path, map[string]any{"content": content, "mode": "interrupt", "client_request_id": requestID}), "id", chatID, "taskId", taskID)))
	}
	call("new instruction").Want(412)
	dbfx.Exec(t, `INSERT INTO kun_run_input_capability(task_id,expires_at) VALUES($1,now()+interval '1 minute')`, taskID)
	call("new instruction").Want(201)
	call("new instruction").Want(200)
	call("different").Want(409)
	if n := dbfx.Count(t, `SELECT count(*) FROM kun_run_input WHERE task_id=$1`, taskID); n != 1 {
		t.Fatal(n)
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM chat_message WHERE chat_session_id=$1 AND content='new instruction' AND task_id=$2`, chatID, taskID); n != 1 {
		t.Fatal("input not owned by exact task")
	}
	dbfx.Exec(t, `UPDATE agent_task_queue SET status='completed' WHERE id=$1`, taskID)
	call("late").Want(409)
}
func TestKunIssueInputUsesOfficialSupplements(t *testing.T) {
	t.Setenv("MULTICA_KUN_INTERRUPT_INPUT", "1")
	f := newSupplementFixture(t, "claude", "running", true)
	req := withURLParams(newRequest(http.MethodPost, "/api/issues/"+f.issueID+"/tasks/"+f.taskID+"/kun-input", map[string]any{"content": "hello", "mode": "supplement", "client_request_id": uuidToString(dbid.NewV7())}), "id", f.issueID, "taskId", f.taskID)
	testutil.Call(t, testHandler.KunCreateRunInput, req).Want(400)
}
