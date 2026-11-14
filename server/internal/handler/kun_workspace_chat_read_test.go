package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/internal/middleware"
	"github.com/multica-ai/multica/server/internal/testutil"
)

// Exercise the same membership middleware as the real routes. Auth identity is
// injected here, never accepted from client input by the production router.
func kunChatCall(t *testing.T, h *Handler, handler http.HandlerFunc, user, workspace, method, param, id, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/api/chat/sessions/"+id+"?status=all", strings.NewReader(body))
	req.Header.Set("X-User-ID", user)
	req.Header.Set("X-Workspace-ID", workspace)
	if param != "" {
		req = withURLParam(req, param, id)
	}
	w := httptest.NewRecorder()
	middleware.RequireWorkspaceMember(h.Queries)(handler).ServeHTTP(w, req)
	return w
}

func kunChatStatus(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		// No bodies, IDs or query errors: this helper is also used on restored data.
		t.Fatalf("handler status=%d want=%d", w.Code, want)
	}
}

func TestKunWorkspaceChatRead(t *testing.T) {
	t.Setenv("MULTICA_KUN_WORKSPACE_CHAT_READ", "1")
	reader := dbfx.User(t, "D21 reader", "d21-reader@example.test")
	dbfx.Member(t, testWorkspaceID, reader, "member")
	outsider := dbfx.User(t, "D21 outsider", "d21-outsider@example.test")
	otherWorkspace := dbfx.Workspace(t, "D21 other workspace", "d21-other-workspace")
	dbfx.Member(t, otherWorkspace, outsider, "member")
	agent := dbfx.Agent(t, "D21 private retired agent", handlerTestRuntimeID(t), testutil.Cols{"visibility": "private", "archived_at": testutil.Raw("now()")})
	project := dbfx.Project(t, "D21 original project")
	session := dbfx.ChatSession(t, agent, testutil.Cols{"project_id": project})
	archived := dbfx.ChatSession(t, agent, testutil.Cols{"status": "archived"})
	message := dbfx.Insert(t, "chat_message", testutil.Cols{"chat_session_id": session, "role": "assistant", "content": "history sentinel"})
	task := dbfx.Task(t, agent, testutil.Cols{"chat_session_id": session, "runtime_id": handlerTestRuntimeID(t), "status": "completed", "result": testutil.Raw(`'{"output":"result sentinel"}'::jsonb`), "error": "error sentinel"})
	dbfx.Insert(t, "task_message", testutil.Cols{"task_id": task, "seq": 1, "type": "text", "content": "execution sentinel"})
	attachment := dbfx.Insert(t, "attachment", testutil.Cols{
		"workspace_id": testWorkspaceID, "chat_session_id": session, "chat_message_id": message,
		"uploader_type": "member", "uploader_id": testUserID, "filename": "history.txt",
		"url": "/uploads/history.txt", "content_type": "text/plain", "size_bytes": 16,
	})
	call := func(fn http.HandlerFunc, user, method, param, id, body string) *httptest.ResponseRecorder {
		return kunChatCall(t, testHandler, fn, user, testWorkspaceID, method, param, id, body)
	}
	listed := call(testHandler.ListChatSessions, reader, "GET", "", "", "")
	kunChatStatus(t, listed, 200)
	var sessions []ChatSessionResponse
	if json.Unmarshal(listed.Body.Bytes(), &sessions) != nil {
		t.Fatal("list decoding failed")
	}
	seen := map[string]ChatSessionResponse{}
	for _, s := range sessions {
		seen[s.ID] = s
	}
	if !seen[session].ReadOnly || seen[session].ProjectID == nil || *seen[session].ProjectID != project || seen[archived].Status != "archived" {
		t.Fatal("history/ownership/project projection failed")
	}
	for _, fn := range []http.HandlerFunc{testHandler.GetChatSession, testHandler.ListChatMessages, testHandler.ListChatMessagesPage, testHandler.GetPendingChatTask, testHandler.KunListChatRuns} {
		kunChatStatus(t, call(fn, reader, "GET", "sessionId", session, ""), 200)
		kunChatStatus(t, call(fn, outsider, "GET", "sessionId", session, ""), 404)
		kunChatStatus(t, call(fn, "", "GET", "sessionId", session, ""), 401)
	}
	messages := call(testHandler.ListChatMessages, reader, "GET", "sessionId", session, "")
	if !strings.Contains(messages.Body.String(), message) || !strings.Contains(messages.Body.String(), "history sentinel") {
		t.Fatal("message not preserved")
	}
	runs := call(testHandler.KunListChatRuns, reader, "GET", "sessionId", session, "")
	if !strings.Contains(runs.Body.String(), task) || !strings.Contains(runs.Body.String(), "result sentinel") {
		t.Fatal("run result not preserved")
	}
	kunChatStatus(t, call(testHandler.ListTaskMessagesByUser, reader, "GET", "taskId", task, ""), 200)
	kunChatStatus(t, call(testHandler.GetTaskContextReceipt, reader, "GET", "taskId", task, ""), 200)
	t.Setenv("MULTICA_KUN_LOG_EXPORT", "1")
	kunChatStatus(t, call(testHandler.KunExportTaskLogs, reader, "GET", "taskId", task, ""), 200)
	kunChatStatus(t, call(testHandler.GetAttachmentByID, reader, "GET", "id", attachment, ""), 200)
	kunChatStatus(t, call(testHandler.GetAttachmentByID, outsider, "GET", "id", attachment, ""), 404)
	kunChatStatus(t, call(testHandler.DeleteAttachment, reader, "DELETE", "id", attachment, ""), 403)
	kunAssertChatWritesDenied(t, testHandler, reader, testWorkspaceID, session)
	for _, role := range []string{"admin", "owner"} {
		dbfx.Exec(t, `UPDATE member SET role=$1 WHERE workspace_id=$2 AND user_id=$3`, role, testWorkspaceID, reader)
		kunChatStatus(t, call(testHandler.GetChatSession, reader, "GET", "sessionId", session, ""), 200)
		kunAssertChatWritesDenied(t, testHandler, reader, testWorkspaceID, session)
	}
	dbfx.Exec(t, `UPDATE member SET role='member' WHERE workspace_id=$1 AND user_id=$2`, testWorkspaceID, reader)
	for _, value := range []string{"", "0", "true"} {
		t.Setenv("MULTICA_KUN_WORKSPACE_CHAT_READ", value)
		kunChatStatus(t, call(testHandler.GetChatSession, reader, "GET", "sessionId", session, ""), 403)
		kunChatStatus(t, call(testHandler.ListTaskMessagesByUser, reader, "GET", "taskId", task, ""), 404)
	}
	t.Setenv("MULTICA_KUN_WORKSPACE_CHAT_READ", "1")
	req := withURLParam(newRequestAs(reader, "GET", "/", nil), "sessionId", session)
	req.Header.Set("X-Actor-Source", "task_token")
	w := httptest.NewRecorder()
	middleware.RequireWorkspaceMember(testHandler.Queries)(http.HandlerFunc(testHandler.GetChatSession)).ServeHTTP(w, req)
	kunChatStatus(t, w, 403)
	if err := testPool.QueryRow(context.Background(), `SELECT content FROM chat_message WHERE id=$1`, message).Scan(new(string)); err != nil {
		t.Fatal("history disappeared")
	}
	t.Run("standalone-read-only-rehearsal", func(t *testing.T) {
		executable, err := os.Executable()
		if err != nil {
			t.Fatal("test executable unavailable")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if built := os.Getenv("MULTICA_KUN_CHAT_REHEARSAL_BINARY"); built != "" {
			executable = built
		}
		cmd := exec.CommandContext(ctx, executable, "-test.run", "^TestKunWorkspaceChatReadRehearsal$", "-test.v")
		cmd.Env = append(os.Environ(), "MULTICA_KUN_CHAT_REHEARSAL=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("standalone rehearsal failed: %s", out)
		}
		if !strings.Contains(string(out), "PASS counts") {
			t.Fatal("rehearsal did not assert data")
		}
		t.Log(string(out))
		unsafe := exec.CommandContext(ctx, executable, "-test.run", "TestKunWorkspaceChatRead")
		unsafe.Env = cmd.Env
		out, err = unsafe.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "exact D21 test selector required") {
			t.Fatal("rehearsal must refuse a selector that could run mutating fixtures")
		}
	})
}

func kunAssertChatWritesDenied(t *testing.T, h *Handler, user, workspace, session string) {
	t.Helper()
	for _, tc := range []struct {
		fn           http.HandlerFunc
		method, body string
	}{
		{h.UpdateChatSession, "PATCH", `{"title":"forbidden"}`},
		{h.UpdateChatSession, "PATCH", `{"project_id":null}`},
		{h.SetChatSessionPinned, "PATCH", `{"pinned":true}`},
		{h.SetChatSessionArchived, "PATCH", `{"archived":true}`},
		{h.DeleteChatSession, "DELETE", ``},
		{h.SendChatMessage, "POST", `{"content":"forbidden"}`},
		{h.MarkChatSessionRead, "POST", ``},
		{h.ClearQueuedChatTasks, "DELETE", ``},
	} {
		kunChatStatus(t, kunChatCall(t, h, tc.fn, user, workspace, tc.method, "sessionId", session, tc.body), 403)
	}
}
