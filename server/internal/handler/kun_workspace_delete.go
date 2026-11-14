package handler

import (
	"errors"
	"context"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/multica-ai/multica/server/internal/projectaccess"
	"github.com/multica-ai/multica/server/internal/util"
)

// Any retained issue/project in the workspace that some principal could not
// delete through its own route (kunHistoricalWrite, management=false).
const kunWorkspaceDeleteHistoricalDenied = `SELECT EXISTS (
 SELECT 1 FROM public.issue o CROSS JOIN unnest($2::uuid[]) p(id)
 WHERE o.workspace_id = $1 AND kun_d21_write.historical($1, 'issue', o.id)
   AND kun_d21_write.allowed($1, 'issue', o.id, p.id, false) IS NOT TRUE
 UNION ALL
 SELECT 1 FROM public.project o CROSS JOIN unnest($2::uuid[]) p(id)
 WHERE o.workspace_id = $1 AND kun_d21_write.historical($1, 'project', o.id)
   AND kun_d21_write.allowed($1, 'project', o.id, p.id, false) IS NOT TRUE
)`

// Deleting a workspace deletes every D21 retained issue/project in it, so it
// needs the frozen historical write grant on each, exactly like deleting them
// one by one; a role or membership gained after installation must not expand
// that set. Principals mirror kunHistoricalWrite. Check before Qoder stop (which
// commits independently), then again using the teardown transaction after it
// locks the workspace and before it changes any business rows.
func (h *Handler) kunHistoricalWorkspaceDelete(w http.ResponseWriter, r *http.Request, workspaceID string, ws pgtype.UUID) bool {
	if h.DB == nil {
		writeError(w, http.StatusInternalServerError, "write authorization unavailable")
		return false
	}
	ctx := r.Context()
	var upgraded bool
	if err := h.DB.QueryRow(ctx, `SELECT to_regnamespace('kun_d21') IS NOT NULL`).Scan(&upgraded); err != nil {
		writeError(w, http.StatusInternalServerError, "write authorization unavailable")
		return false
	}
	if !upgraded {
		return true
	}
	userID := requestUserID(r)
	user, userErr := util.ParseUUID(userID)
	principals := []pgtype.UUID{user}
	if actorType, actorID := h.resolveActor(r, userID, workspaceID); actorType == "agent" {
		task, ok := h.taskFromRequestHeader(r)
		agentUUID, parseErr := util.ParseUUID(actorID)
		if !ok || parseErr != nil || task.AgentID != agentUUID {
			writeError(w, http.StatusForbidden, "write access denied")
			return false
		}
		agent, err := h.Queries.GetAgent(ctx, agentUUID)
		if err != nil || agent.WorkspaceID != ws {
			writeError(w, http.StatusForbidden, "write access denied")
			return false
		}
		principals = projectaccess.RunPrincipals(task, agent.OwnerID)
	} else if userErr != nil {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return false
	}
	var denied bool
	if err := h.DB.QueryRow(ctx, kunWorkspaceDeleteHistoricalDenied, ws, principals).Scan(&denied); err != nil {
		writeError(w, http.StatusInternalServerError, "write authorization unavailable")
		return false
	}
	if denied {
		writeError(w, http.StatusForbidden, "write access denied")
		return false
	}
	return true
}

// Match deleteWorkspaceTasks' three ownership paths while tasks and their
// owners still exist. An already-orphaned input has no provable workspace
// ownership and must not be swept by another workspace's deletion.
const kunWorkspaceTaskSelector = `SELECT t.id FROM agent_task_queue t
JOIN agent a ON a.id = t.agent_id WHERE a.workspace_id = $1
UNION
SELECT t.id FROM agent_task_queue t
JOIN issue i ON i.id = t.issue_id WHERE i.workspace_id = $1
UNION
SELECT t.id FROM agent_task_queue t
JOIN agent_runtime r ON r.id = t.runtime_id WHERE r.workspace_id = $1`

// Patch tables deliberately carry no workspace/task foreign keys. Run inside
// the teardown transaction after locking task owners, BEFORE deleting tasks.
// Instance-wide rows only lose their workspace reference; user credentials and
// consumed signup TOTP steps are unrelated to workspace ownership and stay.
var kunWorkspaceDeleteStatements = []struct {
	table, statement string
}{
	{"issue_progress", `DELETE FROM issue_progress WHERE workspace_id = $1`},
	{"chat_session_progress", `DELETE FROM chat_session_progress WHERE workspace_id = $1`},
	{"kun_repo_connection", `DELETE FROM kun_repo_connection WHERE workspace_id = $1`},
	{"password_reset_audit", `UPDATE password_reset_audit SET workspace_id = NULL WHERE workspace_id = $1`},
	{"github_app_credential", `UPDATE github_app_credential SET workspace_id = NULL WHERE workspace_id = $1`},
	{"kun_run_input", `DELETE FROM kun_run_input WHERE task_id IN (` + kunWorkspaceTaskSelector + `)`},
	{"kun_run_input_capability", `DELETE FROM kun_run_input_capability WHERE task_id IN (` + kunWorkspaceTaskSelector + `)`},
}

func deleteKunPatchWorkspaceRows(ctx context.Context, tx pgx.Tx, workspaceID pgtype.UUID) error {
	for _, step := range kunWorkspaceDeleteStatements {
		// Official-only installs (and individual optional patches) need no
		// cleanup. Check before executing: catching undefined_table would
		// leave PostgreSQL's enclosing teardown transaction aborted.
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, step.table).Scan(&exists); err != nil {
			return fmt.Errorf("find patch table %s: %w", step.table, err)
		}
		if !exists {
			continue
		}
		if _, err := tx.Exec(ctx, step.statement, workspaceID); err != nil {
			return fmt.Errorf("clean patch table %s: %w", step.table, err)
		}
	}
	return nil
}

// kunWorkspaceDeleteGuardKey carries the in-transaction historical-grant recheck
// from DeleteWorkspace into the shared teardown (kunpatch D21, ported to v0.17.0).
type kunWorkspaceDeleteGuardKey struct{}

var errKunWorkspaceDeleteDenied = errors.New("kunpatch: historical workspace delete denied")
