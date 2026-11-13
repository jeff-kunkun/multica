// Package glabmr reads merge requests through the local glab CLI. It is the
// GitLab counterpart of ghpr: the daemon reports what the caller's own
// credentials can see when the server has no token.
package glabmr

import (
	"context"
	"encoding/json"
	"net/url"
	"os/exec"
	"strings"
	"time"

	"github.com/multica-ai/multica/server/internal/kunpatch/ghpr"
)

// List runs `glab mr list --all` in dir. A missing glab, or a directory that is not
// a GitLab checkout, returns an error and no rows; callers keep the gh result.
func List(ctx context.Context, dir string) ([]ghpr.PR, error) {
	return run(ctx, dir, []string{"mr", "list", "--all", "--output", "json", "-P", "20"})
}

func run(ctx context.Context, dir string, args []string) ([]ghpr.PR, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, "glab", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var rows []glabMR
	if err := json.Unmarshal(out, &rows); err != nil {
		// `glab mr view` returns one object rather than a JSON array.
		var row glabMR
		if err := json.Unmarshal(out, &row); err != nil {
			return nil, err
		}
		rows = []glabMR{row}
	}
	prs := make([]ghpr.PR, 0, len(rows))
	for _, row := range rows {
		if row.IID == 0 || row.WebURL == "" {
			continue
		}
		u, err := url.Parse(row.WebURL)
		if err != nil {
			continue
		}
		path, _, ok := strings.Cut(strings.Trim(u.Path, "/"), "/-/merge_requests/")
		parts := strings.Split(path, "/")
		if !ok || len(parts) < 2 {
			continue
		}
		owner, repo := strings.Join(parts[:len(parts)-1], "/"), parts[len(parts)-1]
		state := strings.ToLower(row.State)
		switch state {
		case "opened", "":
			state = "open"
		case "merged":
			state = "merged"
		case "closed":
			state = "closed"
		}
		if row.Draft && state == "open" {
			state = "draft"
		}
		prs = append(prs, ghpr.PR{
			Provider: "gitlab",
			Owner:    owner,
			Repo:     repo,
			Number:   row.IID,
			Title:    row.Title,
			State:    state,
			URL:      row.WebURL,
			Branch:   row.SourceBranch,
			SHA:      row.SHA,
			IsDraft:  row.Draft,
			MergedAt: row.MergedAt,
		})
	}
	return prs, nil
}

type glabMR struct {
	IID          int32      `json:"iid"`
	Title        string     `json:"title"`
	State        string     `json:"state"`
	WebURL       string     `json:"web_url"`
	SourceBranch string     `json:"source_branch"`
	SHA          string     `json:"sha"`
	Draft        bool       `json:"draft"`
	MergedAt     *time.Time `json:"merged_at"`
}
