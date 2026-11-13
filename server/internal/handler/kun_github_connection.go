package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/multica-ai/multica/server/internal/kunpatch/githubapp"
	"github.com/multica-ai/multica/server/internal/kunpatch/repoident"
	"github.com/multica-ai/multica/server/internal/middleware"
)

func kunGitHubEnv(name string) string { return githubapp.Env(name) }
func init() {
	KunRegisterRoutes(KunScopeWorkspace, func(r chi.Router, h *Handler, _ KunRouteDeps) {
		wrap := func(fn http.HandlerFunc) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				if !githubapp.Enabled() {
					http.NotFound(w, r)
					return
				}
				fn(w, r)
			}
		}
		r.Get("/api/kun/github/app", wrap(h.kunAppStatus))
		r.Put("/api/kun/github/app", wrap(h.kunStoreApp))
		r.Get("/api/kun/repos", wrap(h.kunRepoList))
		r.Post("/api/kun/repos", wrap(h.kunRepoConnect))
		r.Delete("/api/kun/repos", wrap(h.kunRepoDisconnect))
		r.Post("/api/kun/repos/reach", wrap(h.kunRepoReach))
		r.Post("/api/kun/pull-requests/report", wrap(h.kunReportPRs))
	})
}

func (h *Handler) kunLoadAppCredential() {
	if !githubapp.Enabled() || h.DB == nil {
		return
	}
	box, err := githubapp.Box()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var c githubapp.Credentials
	var id int64
	var key, hook, secret []byte
	err = h.DB.QueryRow(ctx, `SELECT app_id,slug,client_id,private_key,webhook_secret,client_secret FROM github_app_credential WHERE id=true`).Scan(&id, &c.Slug, &c.ClientID, &key, &hook, &secret)
	if err != nil {
		return
	}
	a, e1 := box.Open(key)
	b, e2 := box.Open(hook)
	d, e3 := box.Open(secret)
	if e1 != nil || e2 != nil || e3 != nil {
		return
	}
	c.AppID = strconv.FormatInt(id, 10)
	c.PrivateKey = string(a)
	c.WebhookSecret = string(b)
	c.ClientSecret = string(d)
	githubapp.Store(c)
}
func kunOwner(w http.ResponseWriter, r *http.Request) bool {
	m, ok := middleware.MemberFromContext(r.Context())
	if !ok || m.Role != "owner" {
		writeError(w, 403, "workspace owner required")
		return false
	}
	return true
}
func (h *Handler) kunAppStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"configured": isGitHubConfigured(), "slug": githubAppSlug(), "browse_ready": isGitHubRepositoryBrowseConfigured()})
}
func (h *Handler) kunStoreApp(w http.ResponseWriter, r *http.Request) {
	if !kunOwner(w, r) {
		return
	}
	for _, name := range []string{"GITHUB_APP_ID", "GITHUB_APP_SLUG", "GITHUB_APP_PRIVATE_KEY", "GITHUB_WEBHOOK_SECRET"} {
		if v := kunOfficialEnv(name); v != "" {
			writeError(w, 409, "environment identity is read only")
			return
		}
	}
	var c githubapp.Credentials
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&c) != nil {
		writeError(w, 400, "invalid credentials")
		return
	}
	id, err := strconv.ParseInt(c.AppID, 10, 64)
	if err != nil || id <= 0 || c.Slug == "" || c.WebhookSecret == "" {
		writeError(w, 400, "app_id, slug, private_key and webhook_secret required")
		return
	}
	if _, err = jwt.ParseRSAPrivateKeyFromPEM([]byte(c.PrivateKey)); err != nil {
		writeError(w, 400, "invalid RSA private key")
		return
	}
	box, err := githubapp.Box()
	if err != nil {
		writeError(w, 503, "credential encryption unavailable")
		return
	}
	key, e1 := box.Seal([]byte(c.PrivateKey))
	hook, e2 := box.Seal([]byte(c.WebhookSecret))
	secret, e3 := box.Seal([]byte(c.ClientSecret))
	if e1 != nil || e2 != nil || e3 != nil {
		writeError(w, 500, "encryption failed")
		return
	}
	m, _ := middleware.MemberFromContext(r.Context())
	tag, err := h.DB.Exec(r.Context(), `INSERT INTO github_app_credential(id,app_id,slug,name,html_url,manage_url,client_id,private_key,webhook_secret,client_secret,created_by,workspace_id) VALUES(true,$1,$2,$2,'','',$3,$4,$5,$6,$7,$8) ON CONFLICT(id) DO UPDATE SET app_id=EXCLUDED.app_id,slug=EXCLUDED.slug,client_id=EXCLUDED.client_id,private_key=EXCLUDED.private_key,webhook_secret=EXCLUDED.webhook_secret,client_secret=EXCLUDED.client_secret,updated_at=now() WHERE github_app_credential.workspace_id=EXCLUDED.workspace_id`, id, c.Slug, c.ClientID, key, hook, secret, m.UserID, m.WorkspaceID)
	if err != nil {
		writeError(w, 500, "credential storage failed")
		return
	}
	if tag.RowsAffected() == 0 {
		writeError(w, 403, "identity belongs to another workspace")
		return
	}
	githubapp.Store(c)
	writeJSON(w, 200, map[string]any{"configured": true, "slug": c.Slug, "restart_for_pr_snapshots": true})
}

type kunRepo struct {
	Key      string `json:"key"`
	URL      string `json:"repo_url"`
	Provider string `json:"provider"`
	Instance string `json:"instance_url"`
	OK       *bool  `json:"reachable"`
}
type kunRepoInput struct {
	URL      string `json:"repo_url"`
	Provider string `json:"provider"`
	Instance string `json:"instance_url"`
	Token    string `json:"access_token"`
}

func kunParseRepo(in kunRepoInput) (kunRepo, error) {
	key := string(repoident.NormalizeURL(in.URL))
	parts := strings.Split(key, "/")
	if len(parts) < 3 {
		return kunRepo{}, errors.New("invalid repository")
	}
	if in.Provider == "" {
		if parts[0] == "github.com" {
			in.Provider = "github"
		} else {
			in.Provider = "gitlab"
		}
	}
	switch in.Provider {
	case "github", "gitlab", "forgejo", "gitea":
	default:
		return kunRepo{}, errors.New("invalid provider")
	}
	if in.Instance == "" {
		u, _ := url.Parse(in.URL)
		if u != nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https") {
			in.Instance = u.Scheme + "://" + u.Host
		} else {
			in.Instance = "https://" + parts[0]
		}
	}
	u, e := url.Parse(in.Instance)
	if e != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") || u.RawQuery != "" || u.Fragment != "" || !strings.EqualFold(u.Hostname(), parts[0]) {
		return kunRepo{}, errors.New("instance must match repository host")
	}
	return kunRepo{Key: key, URL: in.URL, Provider: in.Provider, Instance: strings.TrimRight(in.Instance, "/")}, nil
}

var kunRepoHTTP = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func kunCheckRepo(ctx context.Context, c kunRepo, token string) error {
	p := strings.SplitN(c.Key, "/", 2)
	if len(p) != 2 {
		return errors.New("invalid repository")
	}
	var endpoint string
	switch c.Provider {
	case "github":
		base := c.Instance + "/api/v3"
		if c.Instance == "https://github.com" {
			base = "https://api.github.com"
		}
		endpoint = base + "/repos/" + p[1]
	case "gitlab":
		endpoint = c.Instance + "/api/v4/projects/" + url.PathEscape(p[1])
	default:
		endpoint = c.Instance + "/api/v1/repos/" + p[1]
	}
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return errors.New("invalid repository endpoint")
	}
	if c.Provider == "gitlab" {
		req.Header.Set("PRIVATE-TOKEN", token)
	} else {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := kunRepoHTTP.Do(req)
	if err != nil {
		return errors.New("repository unreachable")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return errors.New("repository access rejected")
	}
	return nil
}
func (h *Handler) kunRepoList(w http.ResponseWriter, r *http.Request) {
	m, _ := middleware.MemberFromContext(r.Context())
	rows, err := h.DB.Query(r.Context(), `SELECT repo_key,repo_url,provider,instance_url,last_lookup_ok FROM kun_repo_connection WHERE workspace_id=$1 ORDER BY repo_key`, m.WorkspaceID)
	if err != nil {
		writeError(w, 500, "list failed")
		return
	}
	defer rows.Close()
	out := []kunRepo{}
	for rows.Next() {
		var c kunRepo
		if rows.Scan(&c.Key, &c.URL, &c.Provider, &c.Instance, &c.OK) != nil {
			writeError(w, 500, "list failed")
			return
		}
		out = append(out, c)
	}
	if rows.Err() != nil {
		writeError(w, 500, "list failed")
		return
	}
	writeJSON(w, 200, out)
}
func (h *Handler) kunRepoConnect(w http.ResponseWriter, r *http.Request) {
	if !kunOwner(w, r) {
		return
	}
	var in kunRepoInput
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&in) != nil {
		writeError(w, 400, "invalid request")
		return
	}
	c, err := kunParseRepo(in)
	if err != nil || in.Token == "" {
		writeError(w, 400, "repository, provider and access_token required")
		return
	}
	box, err := githubapp.Box()
	if err != nil {
		writeError(w, 503, "encryption unavailable")
		return
	}
	if err = kunCheckRepo(r.Context(), c, in.Token); err != nil {
		writeError(w, 502, err.Error())
		return
	}
	enc, err := box.Seal([]byte(in.Token))
	if err != nil {
		writeError(w, 500, "encryption failed")
		return
	}
	m, _ := middleware.MemberFromContext(r.Context())
	_, err = h.DB.Exec(r.Context(), `INSERT INTO kun_repo_connection(workspace_id,repo_key,repo_url,provider,instance_url,access_token,connected_by,last_lookup_ok,last_lookup_at) VALUES($1,$2,$3,$4,$5,$6,$7,true,now()) ON CONFLICT(workspace_id,repo_key) DO UPDATE SET provider=EXCLUDED.provider,instance_url=EXCLUDED.instance_url,access_token=EXCLUDED.access_token,connected_by=EXCLUDED.connected_by,last_lookup_ok=true,last_lookup_at=now()`, m.WorkspaceID, c.Key, c.URL, c.Provider, c.Instance, enc, m.UserID)
	if err != nil {
		writeError(w, 500, "connection storage failed")
		return
	}
	writeJSON(w, 200, c)
}
func (h *Handler) kunRepoDisconnect(w http.ResponseWriter, r *http.Request) {
	if !kunOwner(w, r) {
		return
	}
	key := string(repoident.NormalizeURL(r.URL.Query().Get("repo_url")))
	m, _ := middleware.MemberFromContext(r.Context())
	_, err := h.DB.Exec(r.Context(), `DELETE FROM kun_repo_connection WHERE workspace_id=$1 AND repo_key=$2`, m.WorkspaceID, key)
	if err != nil {
		writeError(w, 500, "disconnect failed")
		return
	}
	w.WriteHeader(204)
}
func (h *Handler) kunRepoReach(w http.ResponseWriter, r *http.Request) {
	var in kunRepoInput
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&in) != nil {
		writeError(w, 400, "invalid request")
		return
	}
	key := string(repoident.NormalizeURL(in.URL))
	m, _ := middleware.MemberFromContext(r.Context())
	var c kunRepo
	var enc []byte
	err := h.DB.QueryRow(r.Context(), `SELECT repo_key,repo_url,provider,instance_url,access_token FROM kun_repo_connection WHERE workspace_id=$1 AND repo_key=$2`, m.WorkspaceID, key).Scan(&c.Key, &c.URL, &c.Provider, &c.Instance, &enc)
	if err != nil {
		writeJSON(w, 200, map[string]any{"state": "unconfigured", "repo_url": in.URL, "next_action": "connect_repository"})
		return
	}
	box, err := githubapp.Box()
	if err != nil {
		writeError(w, 503, "encryption unavailable")
		return
	}
	token, err := box.Open(enc)
	if err != nil {
		writeError(w, 503, "credential cannot be decrypted")
		return
	}
	err = kunCheckRepo(r.Context(), c, string(token))
	ok := err == nil
	_, dbErr := h.DB.Exec(r.Context(), `UPDATE kun_repo_connection SET last_lookup_ok=$3,last_lookup_at=now() WHERE workspace_id=$1 AND repo_key=$2`, m.WorkspaceID, key, ok)
	if dbErr != nil {
		writeError(w, 500, "reach storage failed")
		return
	}
	state := "reachable"
	if !ok {
		state = "unreachable"
	}
	writeJSON(w, 200, map[string]any{"state": state, "reachable": ok, "repo_url": c.URL, "provider": c.Provider})
}
