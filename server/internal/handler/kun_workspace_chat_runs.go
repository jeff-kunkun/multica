package handler

import (
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"net/http"
)

// KunListChatRuns exposes historical results even when their agent was retired.
func (h *Handler) KunListChatRuns(w http.ResponseWriter, r *http.Request) {
	if !kunWorkspaceChatReadEnabled() {
		http.NotFound(w, r)
		return
	}
	user, ok := requireUserID(w, r)
	if !ok {
		return
	}
	workspace := ctxWorkspaceID(r.Context())
	session, ok := h.kunGateChatRead(w, r, user, workspace, chi.URLParam(r, "sessionId"))
	if !ok {
		return
	}
	rows, err := h.DB.Query(r.Context(), `SELECT id FROM agent_task_queue WHERE chat_session_id=$1 ORDER BY created_at,id`, session.ID)
	if err != nil {
		writeError(w, 500, "failed to list chat runs")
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
	rowsErr := rows.Err()
	rows.Close()
	if err != nil || rowsErr != nil {
		writeError(w, 500, "failed to list chat runs")
		return
	}
	out := make([]AgentTaskResponse, 0, len(ids))
	for _, id := range ids {
		task, err := h.Queries.GetAgentTask(r.Context(), id)
		if err != nil {
			writeError(w, 500, "failed to read chat run")
			return
		}
		out = append(out, taskToResponse(task, workspace))
	}
	writeJSON(w, 200, out)
}
