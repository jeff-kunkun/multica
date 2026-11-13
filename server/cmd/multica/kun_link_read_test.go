package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/multica-ai/multica/server/internal/kunpatch/linkread"
)

func TestKunLinkCLI(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		malformed bool
	}{
		{"read", 200, false}, {"denied", 404, false}, {"not-enabled", 404, false}, {"malformed", 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			redirectTestHome(t, t.TempDir())
			t.Setenv("MULTICA_TOKEN", "mat_test-link-read")
			t.Setenv("MULTICA_WORKSPACE_ID", "source-workspace")
			hits := 0
			link := "https://other-alias.example/target/issues/TEST-1?tab=comments&sort=recent#latest"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits++
				if r.Method != "GET" || r.URL.Path != linkread.Route || r.URL.Query().Get("url") != link || r.Header.Get("X-Workspace-ID") != "source-workspace" || r.Header.Get("Authorization") != "Bearer mat_test-link-read" {
					t.Errorf("wrong request: %s %s", r.Method, r.URL)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				if tc.status != 200 {
					_, _ = w.Write([]byte(`{"error":"issue not found"}`))
					return
				}
				if tc.malformed {
					_, _ = w.Write([]byte(`{}`))
					return
				}
				_ = json.NewEncoder(w).Encode(linkread.Response{Issue: linkread.Issue{ID: "issue-id", Title: "linked issue"}, Comments: []linkread.Comment{}, Provenance: linkread.Provenance{WorkspaceID: "target-workspace", WorkspaceSlug: "target", CrossWorkspace: true, ReadAs: "originator", Notice: "Read-only content"}})
			}))
			defer srv.Close()
			t.Setenv("MULTICA_SERVER_URL", srv.URL)
			command := kunLinkCommand()
			read := command.Commands()[0]
			addCommonProfileFlags(read)
			var out bytes.Buffer
			command.SetOut(&out)
			command.SetArgs([]string{"read", link})
			err := command.Execute()
			if tc.status != 200 || tc.malformed {
				if err == nil || out.Len() != 0 {
					t.Fatalf("refused response produced output: err=%v out=%s", err, out.String())
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				var got linkread.Response
				if err := json.Unmarshal(out.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if got.Issue.ID != "issue-id" || !got.Provenance.CrossWorkspace || got.Provenance.WorkspaceSlug != "target" {
					t.Fatalf("lost content/provenance: %+v", got)
				}
			}
			if hits != 1 {
				t.Fatalf("requests=%d", hits)
			}
		})
	}
}

func TestKunLinkCLIInvalidLink(t *testing.T) {
	command := kunLinkCommand()
	command.SetArgs([]string{"read", "javascript:alert(1)"})
	if err := command.Execute(); err == nil {
		t.Fatal("accepted non-issue link")
	}
}
