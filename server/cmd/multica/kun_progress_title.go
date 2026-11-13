package main

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/multica-ai/multica/server/internal/cli"
	"github.com/spf13/cobra"
)

func init() {
	issueCmd.AddCommand(kunProgressCommand("issue"))
	chatCmd.AddCommand(kunProgressCommand("chat"))
}

func kunProgressCommand(kind string) *cobra.Command {
	cmd := &cobra.Command{
		Use: "progress [text]", Short: "Report a progress title or read its history (requires the server progress patch)",
		Args: cobra.MaximumNArgs(1),
	}
	if kind == "issue" {
		cmd.Use = "progress <issue> [text]"
		cmd.Args = cobra.RangeArgs(1, 2)
	} else {
		cmd.Flags().String("session", "", "Chat session ID (defaults to MULTICA_CHAT_SESSION_ID)")
	}
	cmd.Flags().String("tone", "", "working, waiting, stuck, or done (default follows issue status)")
	cmd.Flags().Bool("history", false, "Read the latest 100 progress lines instead of reporting")
	cmd.Flags().String("output", "json", "Output format: json or table")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		id := ""
		if kind == "issue" {
			id, args = args[0], args[1:]
		} else {
			id, _ = cmd.Flags().GetString("session")
			if strings.TrimSpace(id) == "" {
				id = os.Getenv("MULTICA_CHAT_SESSION_ID")
			}
		}
		if strings.TrimSpace(id) == "" {
			return fmt.Errorf("%s progress: resource ID is required", kind)
		}
		history, _ := cmd.Flags().GetBool("history")
		if history && len(args) != 0 {
			return fmt.Errorf("--history takes no text")
		}
		if !history && (len(args) == 0 || strings.TrimSpace(args[0]) == "") {
			return fmt.Errorf("text is required (or use --history)")
		}
		client, err := newAPIClient(cmd)
		if err != nil {
			return err
		}
		ctx, cancel := cli.APIContext(context.Background())
		defer cancel()
		path := "/api/chat/sessions/"
		if kind == "issue" {
			ref, err := resolveIssueRef(ctx, client, id)
			if err != nil {
				return err
			}
			id, path = ref.ID, "/api/issues/"
		}
		path += url.PathEscape(id) + "/progress"
		var out map[string]any
		if history {
			err = client.GetJSON(ctx, path+"?limit=100", &out)
		} else {
			tone, _ := cmd.Flags().GetString("tone")
			err = client.PostJSON(ctx, path, map[string]string{"text": args[0], "tone": tone}, &out)
		}
		if err != nil {
			return err
		}
		output, _ := cmd.Flags().GetString("output")
		if output == "table" {
			items, _ := out["progress"].([]any)
			if !history {
				items = []any{out["current"]}
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				line, _ := item.(map[string]any)
				rows = append(rows, []string{strVal(line, "updated_at"), strVal(line, "tone"), strVal(line, "text")})
			}
			cli.PrintTable(cmd.OutOrStdout(), []string{"UPDATED", "TONE", "TEXT"}, rows)
			return nil
		}
		return cli.PrintJSON(cmd.OutOrStdout(), out)
	}
	return cmd
}
