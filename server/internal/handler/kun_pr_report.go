package handler

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/multica-ai/multica/server/internal/issuestatus"
	"github.com/multica-ai/multica/server/internal/kunpatch/ghpr"
	"github.com/multica-ai/multica/server/internal/middleware"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/protocol"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

func kunOfficialEnv(n string) string { return strings.TrimSpace(os.Getenv(n)) }
func kunValidatePR(p ghpr.PR) error {
	u, err := url.Parse(p.URL)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || p.Number <= 0 || p.Owner == "" || p.Repo == "" {
		return errors.New("invalid pull request")
	}
	switch p.Provider {
	case "", "github", "gitlab":
	default:
		return errors.New("unsupported provider")
	}
	switch p.State {
	case "open", "opened", "closed", "merged", "draft":
	default:
		return errors.New("invalid state")
	}
	return nil
}
func (h *Handler) kunReportPRs(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PullRequests []ghpr.PR `json:"pull_requests"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req) != nil || len(req.PullRequests) > 100 {
		writeError(w, 400, "invalid report")
		return
	}
	for _, p := range req.PullRequests {
		if kunValidatePR(p) != nil {
			writeError(w, 400, "invalid pull request")
			return
		}
	}
	m, _ := middleware.MemberFromContext(r.Context())
	ws, err := h.Queries.GetWorkspace(r.Context(), m.WorkspaceID)
	if err != nil {
		writeError(w, 500, "workspace unavailable")
		return
	}
	for _, p := range req.PullRequests {
		if err = h.kunPersistPR(r.Context(), ws, p); err != nil {
			writeError(w, 500, "report storage failed")
			return
		}
	}
	writeJSON(w, 200, map[string]any{"reported": len(req.PullRequests)})
}
func (h *Handler) kunPersistPR(ctx context.Context, ws db.Workspace, p ghpr.PR) error {
	now := pgtype.Timestamptz{Time: time.Now(), Valid: true}
	merged := pgtype.Timestamptz{}
	if p.MergedAt != nil {
		merged = pgtype.Timestamptz{Time: *p.MergedAt, Valid: true}
	}
	state := strings.ToLower(p.State)
	if state == "opened" {
		state = "open"
	}
	if p.IsDraft && state == "open" {
		state = "draft"
	}
	branch := pgtype.Text{String: p.Branch, Valid: p.Branch != ""}
	var id pgtype.UUID
	var prevState string
	var link func(pgtype.UUID) (int64, error)
	var unlink func(pgtype.UUID) (int64, error)
	var list func() ([]pgtype.UUID, error)
	var listAll func() ([]pgtype.UUID, error)
	if p.Provider == "gitlab" {
		u, _ := url.Parse(p.URL)
		conn, err := h.Queries.UpsertVCSConnection(ctx, db.UpsertVCSConnectionParams{WorkspaceID: ws.ID, Provider: "gitlab", InstanceUrl: "cli://" + u.Host, AccountLogin: "local-cli"})
		if err != nil {
			return err
		}
		prev, e := h.Queries.GetVCSPullRequestByKey(ctx, db.GetVCSPullRequestByKeyParams{ConnectionID: conn.ID, RepoOwner: p.Owner, RepoName: p.Repo, PrNumber: p.Number})
		if e == nil {
			prevState = prev.State
		}
		row, err := h.Queries.UpsertVCSPullRequest(ctx, db.UpsertVCSPullRequestParams{WorkspaceID: ws.ID, ConnectionID: conn.ID, Provider: "gitlab", RepoOwner: p.Owner, RepoName: p.Repo, PrNumber: p.Number, Title: p.Title, State: state, HtmlUrl: p.URL, PrCreatedAt: now, PrUpdatedAt: now, HeadSha: p.SHA, Branch: branch, MergedAt: merged})
		if err != nil {
			return err
		}
		id = row.ID
		link = func(i pgtype.UUID) (int64, error) {
			return h.Queries.LinkIssueToVCSPullRequest(ctx, db.LinkIssueToVCSPullRequestParams{IssueID: i, PullRequestID: id})
		}
		unlink = func(i pgtype.UUID) (int64, error) {
			return h.Queries.UnlinkIssueFromVCSPullRequest(ctx, db.UnlinkIssueFromVCSPullRequestParams{IssueID: i, PullRequestID: id})
		}
		list = func() ([]pgtype.UUID, error) { return h.Queries.ListAutoLinkedIssueIDsForVCSPullRequest(ctx, id) }
		listAll = func() ([]pgtype.UUID, error) { return h.Queries.ListIssueIDsForVCSPullRequest(ctx, id) }
	} else {
		prev, e := h.Queries.GetGitHubPullRequest(ctx, db.GetGitHubPullRequestParams{WorkspaceID: ws.ID, RepoOwner: p.Owner, RepoName: p.Repo, PrNumber: p.Number})
		if e == nil {
			prevState = prev.State
		}
		row, err := h.Queries.UpsertGitHubPullRequest(ctx, db.UpsertGitHubPullRequestParams{WorkspaceID: ws.ID, RepoOwner: p.Owner, RepoName: p.Repo, PrNumber: p.Number, Title: p.Title, State: state, HtmlUrl: p.URL, PrCreatedAt: now, PrUpdatedAt: now, HeadSha: p.SHA, Branch: branch, MergedAt: merged})
		if err != nil {
			return err
		}
		id = row.ID
		link = func(i pgtype.UUID) (int64, error) {
			return h.Queries.LinkIssueToPullRequest(ctx, db.LinkIssueToPullRequestParams{IssueID: i, PullRequestID: id})
		}
		unlink = func(i pgtype.UUID) (int64, error) {
			return h.Queries.UnlinkIssueFromPullRequest(ctx, db.UnlinkIssueFromPullRequestParams{IssueID: i, PullRequestID: id})
		}
		list = func() ([]pgtype.UUID, error) { return h.Queries.ListAutoLinkedIssueIDsForPullRequest(ctx, id) }
		listAll = func() ([]pgtype.UUID, error) { return h.Queries.ListIssueIDsForPullRequest(ctx, id) }
	}
	touched := map[pgtype.UUID]struct{}{}
	if githubFeaturesEnabled(ws) {
		if auto, _ := autoLinkPRsEnabledForWorkspace(ws); auto {
			_, touched = h.reconcileAutoLinks(ctx, ws, id, state, prAutoLinkInput{idents: prClaimedIdentifiers(p.Title, "", p.Branch), permits: func(string) bool { return true }, ambiguous: func(string) bool { return false }, link: link, unlink: unlink, listAuto: list})
		}
		if state == "merged" && prevState != "merged" {
			ids, err := listAll()
			if err != nil {
				return err
			}
			for _, i := range ids {
				touched[i] = struct{}{}
			}
		}
		resolver := issuestatus.NewResolver(ws.ID)
		for i := range touched {
			h.maybeAutoCompleteIssue(ctx, ws.ID, i, resolver)
		}
	}
	h.publish(protocol.EventPullRequestUpdated, uuidToString(ws.ID), "system", "", map[string]any{"pull_request_id": uuidToString(id)})
	return nil
}
