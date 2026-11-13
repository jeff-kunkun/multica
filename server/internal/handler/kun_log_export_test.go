package handler

import (
	"github.com/multica-ai/multica/server/internal/testutil"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestKunLogExportRedactsAndScopes(t *testing.T) {
	t.Setenv("MULTICA_KUN_LOG_EXPORT", "1")
	agent := dbfx.Agent(t, "Exporter", "", testutil.Cols{"custom_env": []byte(`{"API_KEY":"synthetic-opaque-secret"}`)})
	issue := dbfx.Issue(t, "Export logs")
	run := dbfx.Task(t, agent, testutil.Cols{"issue_id": issue, "status": "completed", "completed_at": time.Now()})
	other := dbfx.Task(t, agent, testutil.Cols{"issue_id": issue, "status": "completed", "completed_at": time.Now()})
	for i, id := range []string{run, other} {
		dbfx.Insert(t, "task_message", testutil.Cols{"task_id": id, "seq": i + 1, "type": "text", "content": "message synthetic-opaque-secret"})
	}
	request := func(scope string) *http.Request {
		return withURLParam(newRequest(http.MethodGet, "/api/tasks/"+run+"/logs/export?scope="+scope, nil), "taskId", run)
	}
	var single struct {
		Entries []map[string]any `json:"entries"`
		Count   int              `json:"entry_count"`
	}
	recorder := testutil.Call(t, testHandler.KunExportTaskLogs, request("run")).Want(200)
	recorder.JSON(&single)
	if single.Count != 1 || strings.Contains(single.Entries[0]["content"].(string), "synthetic-opaque-secret") {
		t.Fatalf("bad single-run export: %+v", single)
	}
	var whole struct {
		Count int `json:"entry_count"`
	}
	testutil.Call(t, testHandler.KunExportTaskLogs, request("task")).Want(200).JSON(&whole)
	if whole.Count != 2 {
		t.Fatalf("whole issue count=%d", whole.Count)
	}
	dbfx.Insert(t, "task_message", testutil.Cols{"task_id": other, "seq": 3, "type": "text", "content": "old message", "created_at": time.Now().Add(-48 * time.Hour)})
	testutil.Call(t, testHandler.KunExportTaskLogs, request("hours&hours=24")).Want(200).JSON(&whole)
	if whole.Count != 2 {
		t.Fatalf("time-bounded export includes old messages: %d", whole.Count)
	}
	for _, invalid := range []string{"hours", "hours&hours=721", "hours&hours=invalid", "run&hours=24"} {
		testutil.Call(t, testHandler.KunExportTaskLogs, request(invalid)).Want(400)
	}
	foreign := request("run")
	foreign.Header.Set("X-Workspace-ID", dbfx.Workspace(t, "Foreign", "kun31-foreign"))
	testutil.Call(t, testHandler.KunExportTaskLogs, foreign).Want(404)
	testutil.Call(t, testHandler.KunExportTaskLogs, request("unrecognized")).Want(400)
	t.Setenv("MULTICA_KUN_LOG_EXPORT", "")
	testutil.Call(t, testHandler.KunExportTaskLogs, request("run")).Want(404)
}

func TestKunLogExportRejectsHiddenProject(t *testing.T) {
	t.Setenv("MULTICA_KUN_LOG_EXPORT", "1")
	owner := dbfx.User(t, "Private owner", "kun31-owner@example.invalid")
	project := dbfx.Project(t, "Private logs", testutil.Cols{"visibility": "private", "creator_id": owner})
	issue := dbfx.Issue(t, "Private task", testutil.Cols{"project_id": project})
	agent := dbfx.Agent(t, "Private agent", "")
	run := dbfx.Task(t, agent, testutil.Cols{"issue_id": issue, "status": "completed", "completed_at": time.Now()})
	viewer := dbfx.User(t, "Viewer", "kun31-viewer@example.invalid")
	dbfx.Member(t, testWorkspaceID, viewer, "member")
	request := withURLParam(newRequest(http.MethodGet, "/api/tasks/"+run+"/logs/export", nil), "taskId", run)
	request.Header.Set("X-User-ID", viewer)
	testutil.Call(t, testHandler.KunExportTaskLogs, request).Want(404)
}
