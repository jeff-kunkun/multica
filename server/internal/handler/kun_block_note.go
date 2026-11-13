package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/multica-ai/multica/server/internal/issuestatus"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

type KunBlockFields struct {
	BlockKind   *string `json:"block_kind,omitempty"`
	BlockAction *string `json:"block_action,omitempty"`
}
type kunBlockNoteKey struct{}

func kunBlockValidation(kind, action string) error {
	switch kind {
	case "decision", "permission", "external", "dependency", "capacity":
	default:
		return fmt.Errorf("block_kind must be decision, permission, external, dependency or capacity")
	}
	if strings.TrimSpace(action) == "" || utf8.RuneCountInString(action) > 80 {
		return fmt.Errorf("block_action must describe the next step in 1–80 characters")
	}
	return nil
}

func (h *Handler) kunGuardBlock(w http.ResponseWriter, r *http.Request, issue db.Issue, params db.UpdateIssueParams, fields KunBlockFields, actor string) (*http.Request, bool) {
	if os.Getenv("MULTICA_KUN_RETRY_GUARD") != "1" || !params.Status.Valid || actor != "agent" {
		return r, true
	}
	entry, err := issuestatus.Resolve(r.Context(), h.Queries, issue.WorkspaceID, params.Status.String)
	if err != nil {
		writeError(w, 500, "failed to resolve blocked status")
		return r, false
	}
	if entry.Key != "blocked" {
		return r, true
	}
	kind, action := "", ""
	if fields.BlockKind != nil {
		kind = strings.TrimSpace(*fields.BlockKind)
	}
	if fields.BlockAction != nil {
		action = strings.TrimSpace(*fields.BlockAction)
	}
	if err := kunBlockValidation(kind, action); err != nil {
		writeError(w, 400, err.Error())
		return r, false
	}
	return r.WithContext(context.WithValue(r.Context(), kunBlockNoteKey{}, map[string]string{"close.block_kind": kind, "close.block_action": action})), true
}

func kunPersistBlock(ctx context.Context, q *db.Queries, issue *db.Issue) error {
	note, ok := ctx.Value(kunBlockNoteKey{}).(map[string]string)
	if !ok {
		return nil
	}
	for k, v := range note {
		raw, _ := json.Marshal(v)
		if _, err := q.SetIssueMetadataKey(ctx, db.SetIssueMetadataKeyParams{ID: issue.ID, WorkspaceID: issue.WorkspaceID, Key: k, Value: raw}); err != nil {
			return err
		}
	}
	updated, err := q.GetIssueInWorkspace(ctx, db.GetIssueInWorkspaceParams{ID: issue.ID, WorkspaceID: issue.WorkspaceID})
	if err == nil {
		*issue = updated
	}
	return err
}
