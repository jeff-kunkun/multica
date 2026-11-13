package main

import (
	"net/http"
	"testing"

	"github.com/multica-ai/multica/server/internal/testutil"
)

// Exercise the real router, including /api prefixes, competing official
// resource subrouters, authentication, and workspace membership middleware.
func TestKunProgressRoutes(t *testing.T) {
	fx := testutil.New(testPool, testWorkspaceID, testUserID)
	issue := fx.Issue(t, "Kun router progress")
	agent := fx.Agent(t, "Kun router chat agent", "")
	chat := fx.ChatSession(t, agent)
	fx.Cleanup(t, "DELETE FROM issue_progress WHERE issue_id=$1", issue)
	fx.Cleanup(t, "DELETE FROM chat_session_progress WHERE chat_session_id=$1", chat)
	paths := []string{"/api/issues/" + issue + "/progress", "/api/chat/sessions/" + chat + "/progress"}
	request := func(method, path string, body any, want int) map[string]any {
		t.Helper()
		resp := authRequest(t, method, path, body)
		var out map[string]any
		readJSON(t, resp, &out)
		if resp.StatusCode != want {
			t.Fatalf("%s %s: status=%d want=%d body=%v", method, path, resp.StatusCode, want, out)
		}
		return out
	}
	for _, flag := range []string{"", "0", "true", "1"} {
		t.Setenv("MULTICA_KUN_PROGRESS_TITLE", flag)
		resp, err := http.Get(testServer.URL + "/api/kun/progress/config")
		if err != nil {
			t.Fatal(err)
		}
		var config struct {
			Enabled bool `json:"enabled"`
		}
		readJSON(t, resp, &config)
		if resp.StatusCode != 200 || config.Enabled != (flag == "1") {
			t.Fatalf("config flag=%q: status=%d enabled=%v", flag, resp.StatusCode, config.Enabled)
		}
		if flag != "1" {
			for _, path := range paths {
				request("GET", path, nil, 404)
				request("POST", path, map[string]string{"text": "disabled"}, 404)
			}
		}
	}
	for _, path := range paths {
		unauth, err := http.Get(testServer.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		unauth.Body.Close()
		if unauth.StatusCode != 401 {
			t.Fatalf("unauthenticated %s: %d", path, unauth.StatusCode)
		}
		request("POST", path, map[string]string{"text": "One progress line", "tone": "waiting"}, 200)
		out := request("GET", path+"?limit=100", nil, 200)
		current, ok := out["current"].(map[string]any)
		if !ok || current["text"] != "One progress line" || current["tone"] != "waiting" {
			t.Fatalf("real route round trip: %v", out)
		}
		rows, ok := out["progress"].([]any)
		if !ok || len(rows) != 1 {
			t.Fatalf("history: %v", out)
		}
	}
}
