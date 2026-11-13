package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/multica-ai/multica/server/internal/testutil"
)

func TestKunAccountsReportAndSettingsRoundtrip(t *testing.T) {
	t.Setenv("MULTICA_KUN_ACCOUNT_SWITCH", "1")
	runtimeID := dbfx.Runtime(t, "kun-account-runtime", testutil.Cols{"provider": "claude", "metadata": `{"keep":"official"}`})
	router := chi.NewRouter()
	router.Route("/api/daemon", func(r chi.Router) { testHandler.KunMount(KunScopeDaemon, r, KunRouteDeps{}) })
	path := "/api/daemon/runtimes/" + runtimeID + "/kun-accounts"
	report := func(body any, user string) int {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, newRequestAs(user, "POST", path, body))
		return w.Code
	}
	body := map[string]any{"accounts": []map[string]any{{"cli": "claude", "account": 2, "home": "/synthetic/.claude-account2", "signed_in": true, "exhausted_at": 0, "quota_reset_at": 0}}}
	if got := report(body, testUserID); got != 200 {
		t.Fatalf("report: %d", got)
	}
	var metadata map[string]any
	var raw []byte
	if err := testPool.QueryRow(context.Background(), `SELECT metadata FROM agent_runtime WHERE id=$1`, runtimeID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &metadata); err != nil {
		t.Fatal(err)
	}
	if metadata["keep"] != "official" || metadata["kun_account_switch"] != true || len(metadata["agent_accounts"].([]any)) != 1 {
		t.Fatalf("metadata: %s", raw)
	}
	agentID := dbfx.Agent(t, "kun-account-settings", runtimeID)
	config := map[string]any{"official_key": "preserved", "claude_slots": map[string]any{"accounts": []int{1, 2}, "active_account": 2, "auto_switch": true}}
	w := httptest.NewRecorder()
	testHandler.UpdateAgent(w, withURLParam(newRequest("PUT", "/api/agents/"+agentID, map[string]any{"runtime_config": config}), "id", agentID))
	if w.Code != http.StatusOK {
		t.Fatalf("settings API: %d %s", w.Code, w.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	rc := response["runtime_config"].(map[string]any)
	slots := rc["claude_slots"].(map[string]any)
	if rc["official_key"] != "preserved" || slots["active_account"] != float64(2) || slots["auto_switch"] != true {
		t.Fatalf("settings response: %+v", rc)
	}
	if err := testPool.QueryRow(context.Background(), `SELECT runtime_config FROM agent WHERE id=$1`, agentID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &rc); err != nil || rc["claude_slots"].(map[string]any)["active_account"] != float64(2) {
		t.Fatalf("settings persistence: %s %v", raw, err)
	}
}

func TestKunAccountsReportBoundary(t *testing.T) {
	t.Setenv("MULTICA_KUN_ACCOUNT_SWITCH", "1")
	runtimeID := dbfx.Runtime(t, "kun-report-boundary", testutil.Cols{"provider": "dsh"})
	router := chi.NewRouter()
	router.Route("/api/daemon", func(r chi.Router) { testHandler.KunMount(KunScopeDaemon, r, KunRouteDeps{}) })
	path := "/api/daemon/runtimes/" + runtimeID + "/kun-accounts"
	other := dbfx.User(t, "kun-other", "kun-other@example.com")
	dbfx.Member(t, testWorkspaceID, other, "member")
	for _, tc := range []struct {
		name, user string
		body       any
		want       int
	}{
		{"wrong owner", other, map[string]any{"accounts": []any{}}, 404},
		{"unsupported CLI", testUserID, map[string]any{"accounts": []map[string]any{{"cli": "codex", "account": 1, "home": "/synthetic"}}}, 400},
		{"bad slot", testUserID, map[string]any{"accounts": []map[string]any{{"cli": "dsh", "account": 33, "home": "/synthetic"}}}, 400},
		{"relative home", testUserID, map[string]any{"accounts": []map[string]any{{"cli": "dsh", "account": 1, "home": "relative"}}}, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, newRequestAs(tc.user, "POST", path, tc.body))
			if w.Code != tc.want {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
		})
	}
	t.Setenv("MULTICA_KUN_ACCOUNT_SWITCH", "")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, newRequest("POST", path, map[string]any{"accounts": []any{}}))
	if w.Code != 404 {
		t.Fatalf("disabled endpoint: %d", w.Code)
	}
}
