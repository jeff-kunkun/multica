package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/multica-ai/multica/server/internal/cli"
	"github.com/multica-ai/multica/server/internal/kunpatch/ghpr"
	"github.com/multica-ai/multica/server/internal/kunpatch/glabmr"
	"github.com/spf13/cobra"
	"io"
	"net/url"
)

func init() {
	c := &cobra.Command{Use: "kun-git", Short: "Manage repository connections and report local PRs"}
	for _, op := range []string{"app", "connect", "list", "disconnect", "reach", "report"} {
		op := op
		sub := &cobra.Command{Use: op, Short: op, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return kunRunGit(cmd, op) }}
		sub.Flags().String("repo", "", "Repository URL (reach/disconnect)")
		sub.Flags().String("dir", ".", "Checkout directory (report)")
		sub.Flags().String("provider", "github", "github or gitlab (report)")
		c.AddCommand(sub)
	}
	rootCmd.AddCommand(c)
}
func kunRunGit(cmd *cobra.Command, op string) error {
	client, err := newAPIClient(cmd)
	if err != nil {
		return err
	}
	ctx, cancel := cli.APIContext(context.Background())
	defer cancel()
	var out any
	switch op {
	case "app", "connect":
		raw, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), 65537))
		if err != nil {
			return err
		}
		if len(raw) > 65536 {
			return errors.New("input too large")
		}
		var body any
		if json.Unmarshal(raw, &body) != nil {
			return errors.New("expected credential JSON on stdin")
		}
		if op == "app" {
			err = client.PutJSON(ctx, "/api/kun/github/app", body, &out)
		} else {
			err = client.PostJSON(ctx, "/api/kun/repos", body, &out)
		}
		if err != nil {
			return err
		}
	case "list":
		if err = client.GetJSON(ctx, "/api/kun/repos", &out); err != nil {
			return err
		}
	case "reach":
		repo, _ := cmd.Flags().GetString("repo")
		if repo == "" {
			return errors.New("--repo required")
		}
		if err = client.PostJSON(ctx, "/api/kun/repos/reach", map[string]string{"repo_url": repo}, &out); err != nil {
			return err
		}
	case "disconnect":
		repo, _ := cmd.Flags().GetString("repo")
		if repo == "" {
			return errors.New("--repo required")
		}
		if err = client.DeleteJSON(ctx, "/api/kun/repos?repo_url="+url.QueryEscape(repo)); err != nil {
			return err
		}
		out = map[string]bool{"disconnected": true}
	case "report":
		dir, _ := cmd.Flags().GetString("dir")
		provider, _ := cmd.Flags().GetString("provider")
		var prs []ghpr.PR
		switch provider {
		case "github":
			prs, err = ghpr.List(ctx, dir)
		case "gitlab":
			prs, err = glabmr.List(ctx, dir)
		default:
			return errors.New("--provider must be github or gitlab")
		}
		if err != nil {
			return fmt.Errorf("local PR discovery failed")
		}
		if err = client.PostJSON(ctx, "/api/kun/pull-requests/report", map[string]any{"pull_requests": prs}, &out); err != nil {
			return err
		}
	}
	return json.NewEncoder(cmd.OutOrStdout()).Encode(out)
}
