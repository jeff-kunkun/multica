// Package linkread defines the read-only issue-link contract shared by server and CLI.
package linkread

import (
	"errors"
	"net/url"
	"strings"
)

const Route = "/api/links/issue"

type Link struct{ Slug, Ref string }

// Parse accepts deployment aliases and optional locale/base path prefixes. The
// host is descriptive only: reads always use the configured Multica server.
func Parse(raw string) (Link, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil || u.User != nil || (u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https") || (u.Scheme != "" && u.Host == "") {
		return Link{}, errors.New("invalid issue link")
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	n := len(parts)
	if n < 3 || parts[n-2] != "issues" || parts[n-3] == "" || parts[n-1] == "" || parts[n-1] == "." || parts[n-1] == ".." {
		return Link{}, errors.New("expected /<workspace>/issues/<issue-key-or-uuid>")
	}
	return Link{Slug: parts[n-3], Ref: parts[n-1]}, nil
}

// Explicit fields prevent new official detail fields from crossing this boundary.
type Issue struct {
	ID          string  `json:"id"`
	Identifier  string  `json:"identifier"`
	Title       string  `json:"title"`
	Description *string `json:"description"`
	Status      string  `json:"status"`
	Priority    string  `json:"priority"`
}

type Comment struct {
	ID        string  `json:"id"`
	ParentID  *string `json:"parent_id"`
	Content   string  `json:"content"`
	CreatedAt string  `json:"created_at"`
}

type Provenance struct {
	WorkspaceID    string `json:"workspace_id"`
	WorkspaceSlug  string `json:"workspace_slug"`
	CrossWorkspace bool   `json:"cross_workspace"`
	ReadAs         string `json:"read_as"`
	ReadAt         string `json:"read_at"`
	Notice         string `json:"notice"`
}

type Response struct {
	Issue             Issue      `json:"issue"`
	Comments          []Comment  `json:"comments"`
	CommentsTruncated bool       `json:"comments_truncated"`
	Provenance        Provenance `json:"provenance"`
}
