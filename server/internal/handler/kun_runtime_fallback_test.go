package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/pkg/dbid"
)

func kunFallbackRequest(agentID, primary, target string) *http.Request {
	return withURLParam(newRequest(http.MethodPost, "/api/agents/"+agentID+"/fallback-runtime", map[string]string{"primary_runtime_id": primary, "runtime_id": target}), "id", agentID)
}

func TestKunFallbackDefaultAndInvalidInput(t *testing.T) {
	t.Setenv("MULTICA_KUN_RUNTIME_FALLBACK", "")
	w := httptest.NewRecorder()
	testHandler.KunSwitchFallbackRuntime(w, httptest.NewRequest(http.MethodPost, "/", nil))
	if w.Code != 404 {
		t.Fatal(w.Code)
	}
	t.Setenv("MULTICA_KUN_RUNTIME_FALLBACK", "1")
	testutil.Call(t, testHandler.KunSwitchFallbackRuntime, kunFallbackRequest("any", "bad", "bad")).Want(400)
	testutil.Call(t, testHandler.KunSwitchFallbackRuntime, kunFallbackRequest("any", uuidToString(dbid.NewV7()), "bad")).Want(400)
}

func TestKunFallbackMovesOnlyPendingWork(t *testing.T) {
	if testHandler == nil {
		t.Skip("database unavailable")
	}
	t.Setenv("MULTICA_KUN_RUNTIME_FALLBACK", "1")
	primary := dbfx.Runtime(t, "kun-primary", testutil.Cols{"provider": "claude"})
	fallback := dbfx.Runtime(t, "kun-fallback", testutil.Cols{"provider": "claude"})
	agentID := dbfx.Agent(t, "kun-fallback-agent", primary)
	tasks := map[string]string{}
	for _, status := range []string{"queued", "deferred", "dispatched", "running", "completed"} {
		tasks[status] = dbfx.Task(t, agentID, testutil.Cols{"runtime_id": primary, "issue_id": dbfx.Issue(t, "kun fallback "+status), "status": status})
	}
	testutil.Call(t, testHandler.KunSwitchFallbackRuntime, kunFallbackRequest(agentID, primary, fallback)).Want(200)
	for status, id := range tasks {
		want := primary
		if status == "queued" || status == "deferred" {
			want = fallback
		}
		if got := taskRuntimes(t, id)[id]; got != want {
			t.Errorf("%s moved to %s, want %s", status, got, want)
		}
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM agent WHERE id=$1 AND runtime_id=$2`, agentID, fallback); n != 1 {
		t.Fatal("agent not rebound")
	}
	testutil.Call(t, testHandler.KunSwitchFallbackRuntime, kunFallbackRequest(agentID, primary, fallback)).Want(409)
	testutil.Call(t, testHandler.KunSwitchFallbackRuntime, kunFallbackRequest(agentID, fallback, primary)).Want(200)
}

func TestKunFallbackRejectsIncompatibleTargets(t *testing.T) {
	if testHandler == nil {
		t.Skip("database unavailable")
	}
	t.Setenv("MULTICA_KUN_RUNTIME_FALLBACK", "1")
	for _, kind := range []string{"same", "owner", "provider", "private", "stale", "workspace"} {
		t.Run(kind, func(t *testing.T) {
			primary := dbfx.Runtime(t, "kun-primary-"+kind, testutil.Cols{"provider": "claude"})
			agentID := dbfx.Agent(t, "kun-agent-"+kind, primary)
			cols := testutil.Cols{"provider": "claude"}
			want := 400
			switch kind {
			case "owner", "private":
				stranger := dbfx.User(t, "kun stranger", uuidToString(dbid.NewV7())+"@test.invalid")
				dbfx.Member(t, testWorkspaceID, stranger, "member")
				cols["owner_id"] = stranger
				if kind == "private" {
					cols["visibility"] = "private"
					want = 403
				} else {
					cols["visibility"] = "public"
				}
			case "provider":
				cols["provider"] = "codex"
			case "stale":
				want = 409
			case "workspace":
				cols["workspace_id"] = dbfx.Workspace(t, "other", uuidToString(dbid.NewV7()))
			}
			target := dbfx.Runtime(t, "kun-target-"+kind, cols)
			if kind == "same" {
				target = primary
			}
			expected := primary
			if kind == "stale" {
				expected = uuidToString(dbid.NewV7())
			}
			testutil.Call(t, testHandler.KunSwitchFallbackRuntime, kunFallbackRequest(agentID, expected, target)).Want(want)
			if n := dbfx.Count(t, `SELECT count(*) FROM agent WHERE id=$1 AND runtime_id=$2`, agentID, primary); n != 1 {
				t.Fatal("rejected switch changed binding")
			}
		})
	}
}
