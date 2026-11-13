package handler

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"github.com/go-chi/chi/v5"
	"github.com/multica-ai/multica/server/internal/kunpatch/githubapp"
	"github.com/multica-ai/multica/server/internal/middleware"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func kunG16Request(method, path string, body any, role string) *http.Request {
	r := newRequest(method, path, body)
	return r.WithContext(middleware.SetMemberContext(r.Context(), testWorkspaceID, db.Member{UserID: parseUUID(testUserID), WorkspaceID: parseUUID(testWorkspaceID), Role: role}))
}
func kunG16Env(t *testing.T) {
	t.Helper()
	t.Setenv("MULTICA_KUN_GITHUB_CONNECTION", "1")
	t.Setenv("JWT_SECRET", "synthetic-only-test-deployment")
	for _, n := range []string{"GITHUB_APP_ID", "GITHUB_APP_SLUG", "GITHUB_APP_PRIVATE_KEY", "GITHUB_WEBHOOK_SECRET", "MULTICA_GITHUB_APP_SECRET_KEY"} {
		t.Setenv(n, "")
	}
	githubapp.Store(githubapp.Credentials{})
	t.Cleanup(func() { githubapp.Store(githubapp.Credentials{}) })
}
func TestKunG16AppStorage(t *testing.T) {
	kunG16Env(t)
	ctx := context.Background()
	t.Cleanup(func() { testPool.Exec(ctx, `DELETE FROM github_app_credential`) })
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	c := githubapp.Credentials{AppID: "42", Slug: "synthetic", PrivateKey: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})), WebhookSecret: "synthetic-hook", ClientSecret: "synthetic-client"}
	w := httptest.NewRecorder()
	testHandler.kunStoreApp(w, kunG16Request("PUT", "/", c, "member"))
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	w = httptest.NewRecorder()
	testHandler.kunStoreApp(w, kunG16Request("PUT", "/", c, "owner"))
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), c.WebhookSecret) || strings.Contains(w.Body.String(), "PRIVATE KEY") {
		t.Fatal("secret returned")
	}
	var ciphertext []byte
	if err = testPool.QueryRow(ctx, `SELECT private_key FROM github_app_credential`).Scan(&ciphertext); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(ciphertext), "PRIVATE KEY") {
		t.Fatal("plaintext at rest")
	}
	githubapp.Store(githubapp.Credentials{})
	testHandler.kunLoadAppCredential()
	if githubAppSlug() != c.Slug || githubWebhookSecret() != c.WebhookSecret {
		t.Fatal("stored identity not wired into official GitHub handlers")
	}
	t.Setenv("GITHUB_APP_ID", "99")
	if githubAppSlug() != "" {
		t.Fatal("partial env identity must override entire DB identity")
	}
}
func TestKunG16RepoLifecycle(t *testing.T) {
	kunG16Env(t)
	ctx := context.Background()
	t.Cleanup(func() { testPool.Exec(ctx, `DELETE FROM kun_repo_connection WHERE workspace_id=$1`, testWorkspaceID) })
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "synthetic-token" {
			w.WriteHeader(401)
			return
		}
		if !strings.Contains(r.URL.EscapedPath(), "team%2Frepo") {
			w.WriteHeader(404)
			return
		}
		w.WriteHeader(200)
	}))
	defer upstream.Close()
	in := kunRepoInput{URL: upstream.URL + "/team/repo", Provider: "gitlab", Token: "synthetic-token"}
	w := httptest.NewRecorder()
	testHandler.kunRepoConnect(w, kunG16Request("POST", "/", in, "owner"))
	if w.Code != 200 {
		t.Fatalf("connect %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	testHandler.kunRepoReach(w, kunG16Request("POST", "/", in, "member"))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"reachable":true`) {
		t.Fatalf("reach %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	testHandler.kunRepoList(w, kunG16Request("GET", "/", nil, "member"))
	if strings.Contains(w.Body.String(), in.Token) || !strings.Contains(w.Body.String(), "repo_url") {
		t.Fatal(w.Body.String())
	}
}
func TestKunG16ReportNativeTables(t *testing.T) {
	kunG16Env(t)
	ctx := context.Background()
	t.Cleanup(func() {
		testPool.Exec(ctx, `DELETE FROM github_pull_request WHERE repo_owner='synthetic-g16'`)
		testPool.Exec(ctx, `DELETE FROM vcs_pull_request WHERE repo_owner='synthetic-g16'`)
		testPool.Exec(ctx, `DELETE FROM vcs_connection WHERE instance_url='cli://gitlab.synthetic'`)
	})
	for _, provider := range []string{"github", "gitlab"} {
		body := map[string]any{"pull_requests": []map[string]any{{"provider": provider, "owner": "synthetic-g16", "repo": "repo", "number": 16, "state": "merged", "title": "synthetic PR", "url": "https://" + provider + ".synthetic/synthetic-g16/repo/pull/16"}}}
		w := httptest.NewRecorder()
		testHandler.kunReportPRs(w, kunG16Request("POST", "/", body, "member"))
		if w.Code != 200 {
			t.Fatalf("%s %d %s", provider, w.Code, w.Body.String())
		}
		var state string
		table := "github_pull_request"
		if provider == "gitlab" {
			table = "vcs_pull_request"
		}
		if err := testPool.QueryRow(ctx, `SELECT state FROM `+table+` WHERE workspace_id=$1 AND repo_owner='synthetic-g16'`, testWorkspaceID).Scan(&state); err != nil || state != "merged" {
			t.Fatalf("%s: %s %v", provider, state, err)
		}
	}
}
func TestKunG16DefaultOff(t *testing.T) {
	t.Setenv("MULTICA_KUN_GITHUB_CONNECTION", "")
	r := chi.NewRouter()
	testHandler.KunMount(KunScopeWorkspace, r, KunRouteDeps{})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/api/kun/repos", nil))
	if w.Code != 404 {
		t.Fatal(w.Code)
	}
}
