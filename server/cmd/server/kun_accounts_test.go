package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/multica-ai/multica/server/internal/testutil"
)

func TestKunAccountsRealRoutes(t *testing.T) {
	fx := testutil.New(testPool, testWorkspaceID, testUserID)
	runtime := fx.Runtime(t, "Kun account router", testutil.Cols{"provider": "claude", "metadata": `{"official":"keep"}`})
	path := "/api/daemon/runtimes/" + runtime + "/kun-accounts"
	for _, flag := range []string{"", "1"} {
		t.Setenv("MULTICA_KUN_ACCOUNT_SWITCH", flag)
		resp, err := http.Get(testServer.URL + "/api/kun/accounts/config")
		if err != nil {
			t.Fatal(err)
		}
		var config struct {
			Enabled bool `json:"enabled"`
		}
		readJSON(t, resp, &config)
		if resp.StatusCode != 200 || config.Enabled != (flag == "1") {
			t.Fatalf("config flag %q: %d %+v", flag, resp.StatusCode, config)
		}
		want := 404
		if flag == "1" {
			want = 200
		}
		resp = authRequest(t, "POST", path, map[string]any{"accounts": []map[string]any{{"cli": "claude", "account": 2, "home": "/synthetic/.claude-account2", "signed_in": true}}})
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("report flag %q: %d want %d", flag, resp.StatusCode, want)
		}
	}
	resp, err := http.Post(testServer.URL+path, "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("unauthenticated: %d", resp.StatusCode)
	}
	var raw []byte
	if err := testPool.QueryRow(context.Background(), "SELECT metadata FROM agent_runtime WHERE id=$1", runtime).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var metadata map[string]any
	if err := json.Unmarshal(raw, &metadata); err != nil {
		t.Fatal(err)
	}
	if metadata["official"] != "keep" || metadata["kun_account_switch"] != true {
		t.Fatalf("metadata: %s", raw)
	}
}
