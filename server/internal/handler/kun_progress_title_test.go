package handler

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/multica-ai/multica/server/internal/testutil"
)

func kunProgressCall(t *testing.T, method, path string, body any, status int) kunProgressResponse {
	t.Helper()
	router := chi.NewRouter()
	testHandler.KunMount(KunScopeWorkspace, router, KunRouteDeps{})
	var out kunProgressResponse
	response := testutil.Call(t, router.ServeHTTP, newRequest(method, path, body)).Want(status)
	if status == http.StatusOK {
		response.JSON(&out)
	}
	return out
}

func TestKunProgressIssueRoundTrip(t *testing.T) {
	t.Setenv("MULTICA_KUN_PROGRESS_TITLE", "1")
	id := dbfx.Issue(t, "Kun progress", testutil.Cols{"status": "blocked"})
	dbfx.Cleanup(t, "DELETE FROM issue_progress WHERE issue_id=$1", id)
	var revision int64
	var updatedAt string
	dbfx.QueryRow(t, "SELECT revision, updated_at::text FROM issue WHERE id=$1", id).Scan(&revision, &updatedAt)
	prefix := ""
	number := 0
	dbfx.QueryRow(t, "SELECT w.issue_prefix,i.number FROM issue i JOIN workspace w ON i.workspace_id=w.id WHERE i.id=$1", id).Scan(&prefix, &number)
	path := "/api/issues/" + id + "/progress"
	first := kunProgressCall(t, "GET", path, nil, 200)
	if first.Current != nil {
		t.Fatal("fresh issue has progress")
	}
	result := kunProgressCall(t, "POST", "/api/issues/"+fmt.Sprintf("%s-%d", prefix, number)+"/progress", map[string]string{"text": "  finished\n first step  "}, 200)
	if result.Current == nil || result.Current.Text != "finished first step" || result.Current.Tone != "stuck" || result.Current.AuthorID != testUserID {
		t.Fatalf("unexpected progress: %+v", result)
	}
	kunProgressCall(t, "POST", path, map[string]string{"text": "verified", "tone": "done"}, 200)
	history := kunProgressCall(t, "GET", path+"?limit=100", nil, 200)
	if history.Current == nil || history.Current.Text != "verified" || len(history.Progress) != 2 || history.Progress[0].Text != "verified" {
		t.Fatalf("history/latest mismatch: %+v", history)
	}
	var afterRevision int64
	var afterUpdatedAt string
	dbfx.QueryRow(t, "SELECT revision, updated_at::text FROM issue WHERE id=$1", id).Scan(&afterRevision, &afterUpdatedAt)
	if revision != afterRevision || updatedAt != afterUpdatedAt {
		t.Fatal("progress changed issue content revision or updated_at")
	}
}

func TestKunProgressValidationAndDisabled(t *testing.T) {
	t.Setenv("MULTICA_KUN_PROGRESS_TITLE", "0")
	kunProgressCall(t, "POST", "/api/issues/not-a-uuid/progress", map[string]string{"text": "x"}, 404)
	t.Setenv("MULTICA_KUN_PROGRESS_TITLE", "1")
	id := dbfx.Issue(t, "Kun validation")
	path := "/api/issues/" + id + "/progress"
	for _, body := range []any{map[string]string{"text": "  "}, map[string]string{"text": strings.Repeat("中", 1001)}, map[string]string{"text": "x", "tone": "bogus"}, map[string]any{"text": 123}} {
		kunProgressCall(t, "POST", path, body, 400)
	}
	for _, limit := range []string{"0", "101", "x", "-1"} {
		kunProgressCall(t, "GET", path+"?limit="+limit, nil, 400)
	}
	dbfx.Cleanup(t, "DELETE FROM issue_progress WHERE issue_id=$1", id)
	clipped := kunProgressCall(t, "POST", path, map[string]string{"text": strings.Repeat("中", 600)}, 200)
	if len([]rune(clipped.Current.Text)) != 500 {
		t.Fatal("unicode clip failed")
	}
}

func TestKunProgressHistoryFailureRollsBack(t *testing.T) {
	t.Setenv("MULTICA_KUN_PROGRESS_TITLE", "1")
	id := dbfx.Issue(t, "Kun rollback")
	dbfx.Cleanup(t, "DELETE FROM issue_progress WHERE issue_id=$1", id)
	path := "/api/issues/" + id + "/progress"
	kunProgressCall(t, "POST", path, map[string]string{"text": "before"}, 200)
	dbfx.Exec(t, `ALTER TABLE issue_progress ADD CONSTRAINT kun_test_history_reject CHECK(text <> '__kun_reject_history__')`)
	dbfx.Cleanup(t, `ALTER TABLE issue_progress DROP CONSTRAINT kun_test_history_reject`)
	kunProgressCall(t, "POST", path, map[string]string{"text": "__kun_reject_history__"}, 500)
	after := kunProgressCall(t, "GET", path+"?limit=100", nil, 200)
	if after.Current.Text != "before" || len(after.Progress) != 1 {
		t.Fatalf("partial transaction leaked: %+v", after)
	}
}

func TestKunProgressAccessBoundaries(t *testing.T) {
	t.Setenv("MULTICA_KUN_PROGRESS_TITLE", "1")
	workspace := dbfx.Workspace(t, "Other Kun workspace", "kun-progress-other")
	other := dbfx.Issue(t, "Other progress", testutil.Cols{"workspace_id": workspace})
	for _, method := range []string{"GET", "POST"} {
		kunProgressCall(t, method, "/api/issues/"+other+"/progress", map[string]string{"text": "no"}, 404)
	}
	agent := dbfx.Agent(t, "Kun chat agent", "")
	session := dbfx.ChatSession(t, agent)
	dbfx.Cleanup(t, "DELETE FROM chat_session_progress WHERE chat_session_id=$1", session)
	path := "/api/chat/sessions/" + session + "/progress"
	result := kunProgressCall(t, "POST", path, map[string]string{"text": "chat progress"}, 200)
	if result.Current == nil || result.Current.Text != "chat progress" {
		t.Fatal("chat write failed")
	}
	got := kunProgressCall(t, "GET", path+"?limit=100", nil, 200)
	if len(got.Progress) != 1 || got.Current.Text != "chat progress" {
		t.Fatalf("chat history: %+v", got)
	}
	otherUser := dbfx.User(t, "Other Kun user", "kun-progress-other@example.invalid")
	dbfx.Member(t, testWorkspaceID, otherUser, "member")
	router := chi.NewRouter()
	testHandler.KunMount(KunScopeWorkspace, router, KunRouteDeps{})
	req := newRequest("GET", path, nil)
	req.Header.Set("X-User-ID", otherUser)
	testutil.Call(t, router.ServeHTTP, req).Want(403)
}
