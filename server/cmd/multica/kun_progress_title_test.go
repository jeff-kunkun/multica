package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestKunProgressCLI(t *testing.T) {
	const id = "11111111-2222-3333-4444-555555555555"
	for _, kind := range []string{"issue", "chat"} {
		t.Run(kind, func(t *testing.T) {
			var method, path, limit string
			var body map[string]string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				method, path, limit = r.Method, r.URL.Path, r.URL.Query().Get("limit")
				if method == "POST" {
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
				}
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, `{"current":{"text":"Ready","tone":"waiting"},"progress":[]}`)
			}))
			defer srv.Close()
			t.Setenv("MULTICA_SERVER_URL", srv.URL)
			t.Setenv("MULTICA_WORKSPACE_ID", "ws-test")
			t.Setenv("MULTICA_TOKEN", "mat_test-token")
			t.Setenv("MULTICA_CHAT_SESSION_ID", id)
			prefix := "/api/chat/sessions/"
			args := []string{"Ready"}
			if kind == "issue" {
				prefix, args = "/api/issues/", []string{id, "Ready"}
			}
			cmd := kunProgressCommand(kind)
			cmd.SetOut(io.Discard)
			cmd.Flags().Set("tone", "waiting")
			if err := cmd.RunE(cmd, args); err != nil {
				t.Fatal(err)
			}
			if method != "POST" || path != prefix+id+"/progress" || body["text"] != "Ready" || body["tone"] != "waiting" {
				t.Fatalf("unexpected write: %s %s %v", method, path, body)
			}
			cmd.Flags().Set("history", "true")
			if err := cmd.RunE(cmd, args); err == nil {
				t.Fatal("history accepted text")
			}
			if err := cmd.RunE(cmd, args[:len(args)-1]); err != nil {
				t.Fatal(err)
			}
			if method != "GET" || limit != "100" {
				t.Fatalf("history: %s limit=%s", method, limit)
			}
			cmd.Flags().Set("history", "false")
			if err := cmd.RunE(cmd, args[:len(args)-1]); err == nil {
				t.Fatal("write accepted no text")
			}
		})
	}
}
