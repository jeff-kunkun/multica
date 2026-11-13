package main

import (
	"encoding/json"
	"fmt"
	"net/url"

	"github.com/multica-ai/multica/server/internal/cli"
	"github.com/multica-ai/multica/server/internal/kunpatch/linkread"
	"github.com/spf13/cobra"
)

func init() { rootCmd.AddCommand(kunLinkCommand()) }

func kunLinkCommand() *cobra.Command {
	link := &cobra.Command{Use: "link", Short: "Read an issue link, including another workspace", GroupID: groupAdditional, SilenceUsage: true}
	link.AddCommand(&cobra.Command{
		Use: "read <url>", Short: "Read issue text and recent comments as JSON (server opt-in)",
		Long: "Read an issue URL through your configured Multica server. Keeps the current workspace and task token; the linked host is never fetched. Cross-workspace agent reads require a live, directly human-started run and target access. Requires MULTICA_KUN_LINK_READ=1 on the server. No writes, downloads, or run logs.",
		Args: cobra.ExactArgs(1), RunE: runKunLinkRead,
	})
	return link
}

func runKunLinkRead(cmd *cobra.Command, args []string) error {
	if _, err := linkread.Parse(args[0]); err != nil {
		return err
	}
	client, err := newAPIClient(cmd)
	if err != nil {
		return err
	}
	ctx, cancel := cli.APIContext(cmd.Context())
	defer cancel()
	var out linkread.Response
	if err := client.GetJSON(ctx, linkread.Route+"?"+url.Values{"url": {args[0]}}.Encode(), &out); err != nil {
		return err
	}
	if out.Issue.ID == "" || out.Provenance.WorkspaceID == "" || out.Provenance.Notice == "" {
		return fmt.Errorf("invalid link read response")
	}
	return json.NewEncoder(cmd.OutOrStdout()).Encode(out)
}
