package handler

import (
	"encoding/json"
	"net/http"
	"os"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

func init() {
	KunRegisterRoutes(KunScopeWorkspace, func(r chi.Router, h *Handler, _ KunRouteDeps) {
		r.Post("/api/issues/{id}/kun-stop", h.kunStopWork)
		r.Post("/api/chat/sessions/{sessionId}/kun-stop", h.kunStopWork)
		r.Get("/api/agents/{agentId}/kun-retry", h.kunAgentRetry)
		r.Patch("/api/agents/{agentId}/kun-retry", h.kunAgentRetry)
	})
}

func kunRetryOn(w http.ResponseWriter) bool {
	if os.Getenv("MULTICA_KUN_RETRY_GUARD") != "1" {
		writeError(w, 404, "retry guard is disabled")
		return false
	}
	return true
}

func (h *Handler) kunAgentRetry(w http.ResponseWriter, r *http.Request) {
	if !kunRetryOn(w) {
		return
	}
	user, ok := requireUserID(w, r)
	if !ok {
		return
	}
	ws, ok := parseUUIDOrBadRequest(w, h.resolveWorkspaceID(r), "workspace")
	if !ok {
		return
	}
	id, ok := parseUUIDOrBadRequest(w, chi.URLParam(r, "agentId"), "agent id")
	if !ok {
		return
	}
	a, err := h.Queries.GetAgentInWorkspace(r.Context(), db.GetAgentInWorkspaceParams{ID: id, WorkspaceID: ws})
	if err != nil || uuidToString(a.OwnerID) != user {
		writeError(w, 403, "only the agent owner can configure retries")
		return
	}
	var enabled bool
	if r.Method == http.MethodPatch {
		var req struct {
			Enabled *bool `json:"auto_retry_enabled"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.Enabled == nil {
			writeError(w, 400, "auto_retry_enabled is required")
			return
		}
		err = h.DB.QueryRow(r.Context(), `UPDATE agent SET auto_retry_enabled=$1 WHERE id=$2 AND workspace_id=$3 RETURNING auto_retry_enabled`, *req.Enabled, id, ws).Scan(&enabled)
	} else {
		err = h.DB.QueryRow(r.Context(), `SELECT auto_retry_enabled FROM agent WHERE id=$1 AND workspace_id=$2`, id, ws).Scan(&enabled)
	}
	if err != nil {
		writeError(w, 500, "retry setting unavailable; apply patch schema")
		return
	}
	writeJSON(w, 200, map[string]bool{"auto_retry_enabled": enabled})
}

// kunStopWork follows only official relationships: issue descendants, originating
// runs and delegated runs. No deleted chat-follow graph is restored.
func (h *Handler) kunStopWork(w http.ResponseWriter, r *http.Request) {
	if !kunRetryOn(w) {
		return
	}
	user, ok := requireUserID(w, r)
	if !ok {
		return
	}
	ws, ok := parseUUIDOrBadRequest(w, h.resolveWorkspaceID(r), "workspace")
	if !ok {
		return
	}
	var req struct {
		Related bool `json:"related"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeError(w, 400, "expected {related: boolean}")
		return
	}
	var issueID, chatID pgtype.UUID
	if sid := chi.URLParam(r, "sessionId"); sid != "" {
		session, ok := h.gatePublicChatSessionForUser(w, r, user, uuidToString(ws), sid)
		if !ok {
			return
		}
		chatID = session.ID
	} else {
		issue, ok := h.loadIssueForUser(w, r, chi.URLParam(r, "id"))
		if !ok {
			return
		}
		issueID = issue.ID
	}
	rows, err := h.DB.Query(r.Context(), `WITH RECURSIVE issues(id) AS (
 SELECT id FROM issue WHERE id=$2 AND workspace_id=$1
 UNION SELECT i.id FROM issue i JOIN issues p ON i.parent_issue_id=p.id WHERE $4 AND i.workspace_id=$1
 ), runs(id) AS (
 SELECT t.id FROM agent_task_queue t JOIN agent a ON a.id=t.agent_id WHERE a.workspace_id=$1 AND (t.issue_id IN (SELECT id FROM issues) OR t.chat_session_id=$3)
 UNION SELECT child.id FROM agent_task_queue child JOIN runs parent ON child.delegated_from_task_id=parent.id JOIN agent a ON a.id=child.agent_id WHERE $4 AND a.workspace_id=$1
 ) SELECT id FROM runs ORDER BY id`, ws, issueID, chatID, req.Related)
	if err != nil {
		writeError(w, 500, "failed to resolve related work")
		return
	}
	ids := []pgtype.UUID{}
	for rows.Next() {
		var id pgtype.UUID
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		writeError(w, 500, "failed to read related work")
		return
	}
	actorType, actorID := h.resolveActor(r, user, uuidToString(ws))
	// Validate every target before the first mutation. Links never grant access.
	for _, id := range ids {
		task, err := h.Queries.GetAgentTaskInWorkspace(r.Context(), db.GetAgentTaskInWorkspaceParams{ID: id, WorkspaceID: ws})
		if err != nil {
			writeError(w, 404, "task not found")
			return
		}
		if task.ChatSessionID.Valid {
			chat, err := h.Queries.GetChatSessionInWorkspace(r.Context(), db.GetChatSessionInWorkspaceParams{ID: task.ChatSessionID, WorkspaceID: ws})
			if err != nil || uuidToString(chat.CreatorID) != user {
				writeError(w, 403, "only the creator can stop each related chat")
				return
			}
		} else {
			if !h.requireTaskVisible(w, r, uuidToString(ws), task, 404, "task not found") {
				return
			}
			a, err := h.Queries.GetAgentInWorkspace(r.Context(), db.GetAgentInWorkspaceParams{ID: task.AgentID, WorkspaceID: ws})
			if err != nil || !h.canAccessPrivateAgent(r.Context(), a, actorType, actorID, uuidToString(ws)) {
				writeError(w, 403, "agent access denied")
				return
			}
		}
	}
	cancelled, err := h.TaskService.KunStopRuns(r.Context(), ids, h.taskCancellationActor(r.Context(), actorType, actorID))
	if err != nil {
		writeError(w, 500, "failed to stop related work")
		return
	}
	writeJSON(w, 200, map[string]any{"cancelled_count": len(cancelled), "related": req.Related})
}
