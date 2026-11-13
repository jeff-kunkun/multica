package handler

import (
	"github.com/multica-ai/multica/server/internal/testutil"
	"net/http"
	"testing"
)

func TestKunTitleSimilarity(t *testing.T) {
	for _, tc := range []struct {
		a, b  string
		match bool
	}{
		{"Fix payment retry", "FIX payment retry!", true},
		{"修复支付重试故障", "修复支付重试问题", true},
		{"Payment webhook", "Improve avatars", false},
		{"!!!", "???", false},
	} {
		if got := kunTitleSimilarity(tc.a, tc.b) >= 0.45; got != tc.match {
			t.Errorf("%q vs %q: matched=%v", tc.a, tc.b, got)
		}
	}
}

func TestKunSimilarIssueScope(t *testing.T) {
	t.Setenv("MULTICA_KUN_ISSUE_ACTIONS", "1")
	project := dbfx.Project(t, "Payment")
	wanted := dbfx.Issue(t, "Repair payment webhook retries", testutil.Cols{"project_id": project})
	other := dbfx.Project(t, "Other project")
	dbfx.Issue(t, "Repair payment webhook retries", testutil.Cols{"project_id": other})
	dbfx.Issue(t, "Repair payment webhook retries", testutil.Cols{"project_id": project, "status": "done"})
	var result struct {
		Candidates []kunSimilarIssue `json:"candidates"`
	}
	testutil.Call(t, testHandler.KunSimilarIssues, newRequest(http.MethodGet, "/api/kun/issue-actions/similar?project_id="+project+"&title=Repair+payment+webhook+retry", nil)).Want(200).JSON(&result)
	if len(result.Candidates) != 1 || result.Candidates[0].ID != wanted {
		t.Fatalf("wrong suggestions: %+v", result.Candidates)
	}
}

func TestKunSimilarIssuePrivateProject(t *testing.T) {
	t.Setenv("MULTICA_KUN_ISSUE_ACTIONS", "1")
	project := dbfx.Project(t, "Private", testutil.Cols{"visibility": "private", "creator_id": dbfx.User(t, "Private owner", "private-kun25@example.invalid")})
	dbfx.Issue(t, "Hidden payment webhook", testutil.Cols{"project_id": project})
	viewer := dbfx.User(t, "Regular viewer", "viewer-kun25@example.invalid")
	dbfx.Member(t, testWorkspaceID, viewer, "member")
	req := newRequest(http.MethodGet, "/api/kun/issue-actions/similar?project_id="+project+"&title=Hidden+payment+webhook", nil)
	req.Header.Set("X-User-ID", viewer)
	testutil.Call(t, testHandler.KunSimilarIssues, req).Want(404)
}

func TestKunSimilarIssueDisabledAndValidation(t *testing.T) {
	t.Setenv("MULTICA_KUN_ISSUE_ACTIONS", "")
	testutil.Call(t, testHandler.KunSimilarIssues, newRequest(http.MethodGet, "/api/kun/issue-actions/similar", nil)).Want(404)
	t.Setenv("MULTICA_KUN_ISSUE_ACTIONS", "1")
	testutil.Call(t, testHandler.KunSimilarIssues, newRequest(http.MethodGet, "/api/kun/issue-actions/similar?project_id=broken&title=abc", nil)).Want(400)
}
