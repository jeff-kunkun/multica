package handler

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/multica-ai/multica/server/internal/testutil"
)

func TestKunProgressPrivateProject(t *testing.T) {
	t.Setenv("MULTICA_KUN_PROGRESS_TITLE", "1")
	f := newPrivateProjectFixture(t)
	dbfx.Cleanup(t, "DELETE FROM issue_progress WHERE issue_id=$1", f.secretIssue)
	path := "/api/issues/" + f.secretIssue + "/progress"
	router := chi.NewRouter()
	testHandler.KunMount(KunScopeWorkspace, router, KunRouteDeps{})
	for _, method := range []string{"GET", "POST"} {
		req := asUser(newRequest(method, path, map[string]string{"text": "private progress"}), f.outsider)
		testutil.Call(t, router.ServeHTTP, req).Want(404)
	}
	req := asUser(newRequest("POST", path, map[string]string{"text": "private progress"}), f.insider)
	testutil.Call(t, router.ServeHTTP, req).Want(200)
	for _, method := range []string{"GET", "POST"} {
		req := asUser(newRequest(method, path, map[string]string{"text": "must not overwrite"}), f.outsider)
		testutil.Call(t, router.ServeHTTP, req).Want(404)
	}
	out := kunProgressCall(t, "GET", path+"?limit=100", nil, 200)
	if out.Current.Text != "private progress" || len(out.Progress) != 1 {
		t.Fatalf("denied writer changed progress: %+v", out)
	}
}

func TestKunProgressChatDeniedWrites(t *testing.T) {
	t.Setenv("MULTICA_KUN_PROGRESS_TITLE", "1")
	agent := dbfx.Agent(t, "Kun private chat", "")
	session := dbfx.ChatSession(t, agent)
	dbfx.Cleanup(t, "DELETE FROM chat_session_progress WHERE chat_session_id=$1", session)
	path := "/api/chat/sessions/" + session + "/progress"
	other := dbfx.User(t, "Kun chat outsider", "kun-progress-denied@example.invalid")
	dbfx.Member(t, testWorkspaceID, other, "member")
	router := chi.NewRouter()
	testHandler.KunMount(KunScopeWorkspace, router, KunRouteDeps{})
	for _, method := range []string{"GET", "POST"} {
		testutil.Call(t, router.ServeHTTP, asUser(newRequest(method, path, map[string]string{"text": "denied"}), other)).Want(403)
		req := newRequest(method, path, map[string]string{"text": "denied"})
		req.Header.Set("X-Workspace-ID", dbfx.Workspace(t, "Kun foreign chat workspace", "kun-chat-foreign-"+strings.ToLower(method)))
		testutil.Call(t, router.ServeHTTP, req).Want(404)
	}
	out := kunProgressCall(t, "GET", path+"?limit=100", nil, 200)
	if out.Current != nil || len(out.Progress) != 0 {
		t.Fatalf("denied write persisted: %+v", out)
	}
}

func TestKunProgressRejectsMalformedBody(t *testing.T) {
	for _, body := range []string{
		`{"text":"first"} {"text":"second"}`,
		`{"text":"first"} trailing`,
		`null`,
		`[]`,
		`{"text":"` + strings.Repeat("a", 8192) + `"}`,
	} {
		rec := httptest.NewRecorder()
		_, ok := kunDecodeProgress(rec, httptest.NewRequest("POST", "/", strings.NewReader(body)), "working")
		if ok || rec.Code != 400 {
			t.Fatalf("malformed body accepted (length %d): status=%d", len(body), rec.Code)
		}
	}
}
