package handler

import (
	"net/http"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/internal/testutil"
)

func TestKunLogExportChatCreatorOnly(t *testing.T) {
	t.Setenv("MULTICA_KUN_LOG_EXPORT", "1")
	agent := dbfx.Agent(t, "Chat agent", "")
	session := dbfx.ChatSession(t, agent)
	run := dbfx.Task(t, agent, testutil.Cols{"chat_session_id": session, "status": "completed", "completed_at": time.Now()})
	request := func(scope string) *http.Request {
		return withURLParam(newRequest(http.MethodGet, "/api/tasks/"+run+"/logs/export?scope="+scope, nil), "taskId", run)
	}
	testutil.Call(t, testHandler.KunExportTaskLogs, request("run")).Want(200)
	testutil.Call(t, testHandler.KunExportTaskLogs, request("task")).Want(400)
	viewer := dbfx.User(t, "Other chat viewer", "kun31-chat-viewer@example.invalid")
	dbfx.Member(t, testWorkspaceID, viewer, "member")
	foreign := request("run")
	foreign.Header.Set("X-User-ID", viewer)
	testutil.Call(t, testHandler.KunExportTaskLogs, foreign).Want(404)
}
