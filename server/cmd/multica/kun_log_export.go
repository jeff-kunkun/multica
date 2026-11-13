package main

import (
	"encoding/json"
	"fmt"
	"github.com/multica-ai/multica/server/internal/cli"
	"github.com/spf13/cobra"
	"net/url"
	"os"
)

func init() {
	logs := &cobra.Command{Use: "logs", Short: "Export redacted run transcripts", GroupID: groupAdditional}
	export := &cobra.Command{Use: "export <run-id>", Short: "Download redacted run logs", Args: cobra.ExactArgs(1), RunE: runKunLogExport}
	export.Flags().String("scope", "run", "run, task, or hours")
	export.Flags().Int("hours", 0, "Lookback hours (1-720; scope hours only)")
	export.Flags().String("output", "-", "Destination file, or - for stdout; existing files are preserved")
	logs.AddCommand(export)
	rootCmd.AddCommand(logs)
}

func runKunLogExport(cmd *cobra.Command, args []string) error {
	client, err := newAPIClient(cmd)
	if err != nil {
		return err
	}
	scope, _ := cmd.Flags().GetString("scope")
	hours, _ := cmd.Flags().GetInt("hours")
	output, _ := cmd.Flags().GetString("output")
	query := url.Values{"scope": {scope}}
	if hours != 0 {
		query.Set("hours", fmt.Sprint(hours))
	}
	ctx, cancel := cli.APIContext(cmd.Context())
	defer cancel()
	var bundle json.RawMessage
	if err := client.GetJSON(ctx, "/api/tasks/"+url.PathEscape(args[0])+"/logs/export?"+query.Encode(), &bundle); err != nil {
		return err
	}
	var header struct {
		Format    string `json:"format"`
		Version   int    `json:"version"`
		Redaction struct {
			Patterns    bool `json:"pattern_rules"`
			Environment bool `json:"known_environment_values"`
		} `json:"redaction"`
	}
	if err := json.Unmarshal(bundle, &header); err != nil || header.Format != "multica.log-export" || header.Version != 1 || !header.Redaction.Patterns || !header.Redaction.Environment {
		return fmt.Errorf("invalid redacted log export response")
	}
	if output == "-" {
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(bundle))
		return err
	}
	file, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(append(bundle, '\n'))
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}
