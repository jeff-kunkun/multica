package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/pkg/dbid"

	"github.com/go-chi/chi/v5"
	"github.com/multica-ai/multica/server/internal/auth"
	"github.com/multica-ai/multica/server/internal/kunpatch/linkread"
	"github.com/multica-ai/multica/server/internal/middleware"
	"github.com/multica-ai/multica/server/internal/testutil"
)

type kunLinkFixture struct{ ws, slug, issue, originator, agent, task, token string }

func newKunLinkFixture(t *testing.T) kunLinkFixture {
	t.Helper()
	t.Setenv("MULTICA_KUN_LINK_READ", "1")
	slug := "kun-link-" + uuidToString(dbid.NewV7())
	ws := dbfx.Workspace(t, "Link target", slug, testutil.Cols{"issue_prefix": "LINK"})
	user := dbfx.User(t, "Link originator", slug+"@example.test")
	dbfx.Member(t, testWorkspaceID, user, "member")
	dbfx.Member(t, ws, user, "member")
	issue := dbfx.Issue(t, "Linked issue", testutil.Cols{"workspace_id": ws, "description": "linked body", "metadata": `{"must_not_export":"hidden-metadata"}`})
	dbfx.Comment(t, issue, "linked comment", testutil.Cols{"workspace_id": ws})
	agent := createHandlerTestAgent(t, "link reader", []byte("[]"))
	sourceIssue := dbfx.Issue(t, "Source issue")
	task := dbfx.Task(t, agent, testutil.Cols{"issue_id": sourceIssue, "status": "running", "runtime_id": handlerTestRuntimeID(t), "originator_user_id": user, "accountable_user_id": user, "originator_source": "direct_human"})
	token := "mat_kun-link-fixture-" + task
	dbfx.Insert(t, "task_token", testutil.Cols{"token_hash": auth.HashToken(token), "task_id": task, "agent_id": agent, "workspace_id": testWorkspaceID, "user_id": testUserID, "expires_at": testutil.Raw("now() + interval '1 hour'")})
	return kunLinkFixture{ws, slug, issue, user, agent, task, token}
}

func kunLinkRouter() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Auth(testHandler.Queries, nil, nil))
	testHandler.KunMount(KunScopeUser, r, KunRouteDeps{})
	r.Group(func(r chi.Router) {
		r.Use(middleware.RequireWorkspaceMember(testHandler.Queries))
		r.Get("/api/issues/{id}", testHandler.GetIssue)
	})
	return r
}

func (f kunLinkFixture) request(method, ref string) *http.Request {
	if ref == "" {
		ref = f.issue
	}
	req := httptest.NewRequest(method, linkread.Route+"?"+url.Values{"url": {"https://alias.example/" + f.slug + "/issues/" + ref}}.Encode(), nil)
	req.Header.Set("Authorization", "Bearer "+f.token)
	req.Header.Set("X-Workspace-ID", testWorkspaceID)
	return req
}

func kunLinkCall(t *testing.T, req *http.Request, status int) *httptest.ResponseRecorder {
	t.Helper()
	rr := httptest.NewRecorder()
	kunLinkRouter().ServeHTTP(rr, req)
	if rr.Code != status {
		t.Fatalf("status=%d want=%d body=%s", rr.Code, status, rr.Body.String())
	}
	return rr
}

func TestKunLinkReadSuccessAndBinding(t *testing.T) {
	f := newKunLinkFixture(t)
	for _, ref := range []string{f.issue, "LINK-1", "link-1"} {
		rr := kunLinkCall(t, f.request("GET", ref), 200)
		var out linkread.Response
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out.Issue.ID != f.issue || out.Issue.Description == nil || *out.Issue.Description != "linked body" || len(out.Comments) != 1 || out.Comments[0].Content != "linked comment" || !out.Provenance.CrossWorkspace || out.Provenance.ReadAs != f.originator || out.Provenance.WorkspaceID != f.ws {
			t.Fatalf("unexpected content: %+v", out)
		}
		if strings.Contains(rr.Body.String(), "hidden-metadata") || strings.Contains(rr.Body.String(), "source_context") || rr.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("unexpected detail fields/cache policy")
		}
	}
	// The ordinary endpoint stays bound to the source workspace.
	req := f.request("GET", "")
	req.URL, _ = url.Parse("/api/issues/" + f.issue)
	kunLinkCall(t, req, 404)
	req = f.request("GET", "")
	req.Header.Set("X-Workspace-ID", f.ws)
	kunLinkCall(t, req, 403)
	req = f.request("GET", "")
	req.Header.Set("X-Workspace-Slug", f.slug)
	kunLinkCall(t, req, 403)
}

func TestKunLinkReadMembershipAndOriginatorRefusals(t *testing.T) {
	cases := []struct {
		name, query string
		status      int
	}{
		{"not-target-member", `DELETE FROM member WHERE user_id=$1 AND workspace_id=$2`, 404},
		{"revoked-source-member", `DELETE FROM member WHERE user_id=$1 AND workspace_id=$2`, 404},
		{"automation", `UPDATE agent_task_queue SET originator_source='trigger_owner' WHERE originator_user_id=$1`, 403},
		{"delegated", `UPDATE agent_task_queue SET originator_source='delegation' WHERE originator_user_id=$1`, 403},
		{"no-originator", `UPDATE agent_task_queue SET originator_user_id=NULL WHERE originator_user_id=$1`, 403},
		{"finished", `UPDATE agent_task_queue SET status='completed' WHERE originator_user_id=$1`, 401},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newKunLinkFixture(t)
			if tc.name == "revoked-source-member" {
				t.Cleanup(func() {
					dbfx.Exec(t, `INSERT INTO member(workspace_id,user_id,role) VALUES($1,$2,'owner')`, testWorkspaceID, testUserID)
				})
			}
			if tc.name == "revoked-source-member" {
				dbfx.Exec(t, tc.query, testUserID, testWorkspaceID)
			} else if strings.Contains(tc.query, "$2") {
				dbfx.Exec(t, tc.query, f.originator, f.ws)
			} else {
				dbfx.Exec(t, tc.query, f.originator)
			}
			rr := kunLinkCall(t, f.request("GET", ""), tc.status)
			if strings.Contains(rr.Body.String(), "linked body") {
				t.Fatal("leaked body")
			}
		})
	}
}

func TestKunLinkReadPrivateProjectRequiresBothPrincipals(t *testing.T) {
	f := newKunLinkFixture(t)
	project := dbfx.Project(t, "Private target", testutil.Cols{"workspace_id": f.ws, "visibility": "private"})
	dbfx.Exec(t, `UPDATE issue SET project_id=$1 WHERE id=$2`, project, f.issue)
	missing := kunLinkCall(t, f.request("GET", "LINK-99999"), 404).Body.String()
	if got := kunLinkCall(t, f.request("GET", ""), 404).Body.String(); got != missing {
		t.Fatal("hidden issue differs from missing")
	}
	dbfx.InsertNoID(t, "project_member", testutil.Cols{"workspace_id": f.ws, "project_id": project, "user_id": f.originator}, "project_id=$1 AND user_id=$2", project, f.originator)
	// Originator alone is insufficient; the owner is not even a member yet.
	kunLinkCall(t, f.request("GET", ""), 404)
	dbfx.Member(t, f.ws, testUserID, "member")
	kunLinkCall(t, f.request("GET", ""), 404)
	dbfx.InsertNoID(t, "project_member", testutil.Cols{"workspace_id": f.ws, "project_id": project, "user_id": testUserID}, "project_id=$1 AND user_id=$2", project, testUserID)
	kunLinkCall(t, f.request("GET", ""), 200)
	dbfx.Exec(t, `DELETE FROM project_member WHERE project_id=$1 AND user_id=$2`, project, f.originator)
	kunLinkCall(t, f.request("GET", ""), 404)
}

func TestKunLinkReadDisabledUnauthenticatedAndWriteMethods(t *testing.T) {
	f := newKunLinkFixture(t)
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		kunLinkCall(t, f.request(method, ""), 405)
	}
	req := f.request("GET", "")
	req.Header.Del("Authorization")
	req.Header.Set("X-Actor-Source", "task_token")
	req.Header.Set("X-User-ID", testUserID)
	req.Header.Set("X-Task-ID", f.task)
	kunLinkCall(t, req, 401)
	t.Setenv("MULTICA_KUN_LINK_READ", "")
	kunLinkCall(t, f.request("GET", ""), 404)
}

func TestKunLinkReadSameWorkspaceAndWrongWorkspaceUUID(t *testing.T) {
	f := newKunLinkFixture(t)
	own := dbfx.Issue(t, "Own issue")
	req := f.request("GET", own)
	kunLinkCall(t, req, 404)
	f.slug = handlerTestWorkspaceSlug
	rr := kunLinkCall(t, f.request("GET", own), 200)
	var out linkread.Response
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Provenance.CrossWorkspace || out.Issue.ID != own {
		t.Fatal("wrong provenance")
	}
}

func TestKunLinkReadHumanAndForgedAgentHeaders(t *testing.T) {
	f := newKunLinkFixture(t)
	raw, _ := insertTestPAT(t, time.Now().Add(time.Hour))
	req := f.request("GET", "")
	req.Header.Set("Authorization", "Bearer "+raw)
	req.Header.Set("X-Actor-Source", "task_token")
	req.Header.Set("X-Task-ID", f.task)
	req.Header.Set("X-Agent-ID", f.agent)
	// PAT cannot borrow the run originator's membership via client headers.
	kunLinkCall(t, req.Clone(req.Context()), 404)
	dbfx.Member(t, f.ws, testUserID, "member")
	kunLinkCall(t, req.Clone(req.Context()), 200)
	project := dbfx.Project(t, "Human private", testutil.Cols{"workspace_id": f.ws, "visibility": "private"})
	dbfx.Exec(t, `UPDATE issue SET project_id=$1 WHERE id=$2`, project, f.issue)
	kunLinkCall(t, req.Clone(req.Context()), 404)
	dbfx.Exec(t, `UPDATE member SET role='admin' WHERE workspace_id=$1 AND user_id=$2`, f.ws, testUserID)
	// v0.17.0: workspace admins no longer see private projects they are not members of.
	kunLinkCall(t, req.Clone(req.Context()), 404)
}

func TestKunLinkReadExpiredToken(t *testing.T) {
	f := newKunLinkFixture(t)
	dbfx.Exec(t, `UPDATE task_token SET expires_at=now()-interval '1 minute' WHERE task_id=$1`, f.task)
	kunLinkCall(t, f.request("GET", ""), 401)
}

func TestKunLinkReadCommentLimit(t *testing.T) {
	f := newKunLinkFixture(t)
	for i := 0; i < 101; i++ {
		dbfx.Comment(t, f.issue, fmt.Sprintf("comment-%03d", i), testutil.Cols{"workspace_id": f.ws})
	}
	rr := kunLinkCall(t, f.request("GET", ""), 200)
	var out linkread.Response
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Comments) != 100 || !out.CommentsTruncated || out.Comments[99].Content != "comment-100" {
		t.Fatal("latest comments not bounded correctly")
	}
}
