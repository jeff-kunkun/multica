package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/multica-ai/multica/server/pkg/agent"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/dbid"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

func init() {
	KunRegisterRoutes(KunScopeWorkspace, func(r chi.Router, h *Handler, _ KunRouteDeps) {
		r.Post("/issues/{id}/tasks/{taskId}/kun-input", h.KunCreateRunInput)
		r.Post("/chat-sessions/{id}/tasks/{taskId}/kun-input", h.KunCreateRunInput)
	})
	KunRegisterRoutes(KunScopeDaemon, func(r chi.Router, h *Handler, _ KunRouteDeps) {
		r.Post("/tasks/{taskId}/kun-input/claim", h.KunClaimRunInput)
		r.Post("/tasks/{taskId}/kun-input/ack", h.KunAckRunInput)
	})
}
func kunInputGate(w http.ResponseWriter) bool {
	if !agent.KunInputEnabled() {
		writeError(w, 404, "not found")
		return false
	}
	return true
}

func (h *Handler) KunCreateRunInput(w http.ResponseWriter, r *http.Request) {
	if !kunInputGate(w) {
		return
	}
	user, ok := requireUserID(w, r)
	if !ok {
		return
	}
	actorType, _ := h.resolveActor(r, user, ctxWorkspaceID(r.Context()))
	if actorType != "member" {
		writeError(w, 403, "live input requires a member")
		return
	}
	var task db.AgentTaskQueue
	var chat db.ChatSession
	if strings.Contains(r.URL.Path, "/chat-sessions/") {
		chat, ok = h.gatePublicChatSessionForUser(w, r, user, ctxWorkspaceID(r.Context()), chi.URLParam(r, "id"))
		if !ok {
			return
		}
		if chat.Status == "archived" {
			writeError(w, 409, "chat is archived")
			return
		}
		if !h.requireChatProjectVisible(w, r, ctxWorkspaceID(r.Context()), chat.ProjectID, chat.AgentID) {
			return
		}
		var err error
		taskID, valid := parseUUIDOrBadRequest(w, chi.URLParam(r, "taskId"), "task_id")
		if !valid {
			return
		}
		task, err = h.Queries.GetAgentTask(r.Context(), taskID)
		if err != nil || task.ChatSessionID != chat.ID {
			writeError(w, 404, "task not found")
			return
		}
		target, err := h.Queries.GetAgent(r.Context(), chat.AgentID)
		if err != nil || !h.canInvokeAgent(r.Context(), target, "member", user, user, ctxWorkspaceID(r.Context())) {
			writeError(w, 403, "invocation not allowed")
			return
		}
	} else {
		_, task, _, ok = h.loadTaskSupplementTarget(w, r)
		if !ok {
			return
		}
	}
	var req struct {
		Content   string `json:"content"`
		Mode      string `json:"mode"`
		RequestID string `json:"client_request_id"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req) != nil || strings.TrimSpace(req.Content) == "" || len(req.Content) > 32000 || strings.ContainsRune(req.Content, 0) || (req.Mode != "interrupt" && req.Mode != "supplement") {
		writeError(w, 400, "invalid input")
		return
	}
	if !chat.ID.Valid && req.Mode == "supplement" {
		writeError(w, 400, "use official task supplements for issue comments")
		return
	}
	requestID, ok := parseUUIDOrBadRequest(w, req.RequestID, "client_request_id")
	if !ok {
		return
	}
	tx, err := h.TxStarter.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "input transaction failed")
		return
	}
	defer tx.Rollback(r.Context())
	// Lock the exact task against completion and deletion, never pick a newer run.
	var runStatus string
	err = tx.QueryRow(r.Context(), `SELECT status FROM agent_task_queue WHERE id=$1 FOR UPDATE`, task.ID).Scan(&runStatus)
	if err != nil {
		writeError(w, 409, "run has ended")
		return
	}
	var existingID, existingContent, existingMode, status string
	err = tx.QueryRow(r.Context(), `SELECT id,content,mode,status FROM kun_run_input WHERE task_id=$1 AND author_id=$2 AND client_request_id=$3`, task.ID, parseUUID(user), requestID).Scan(&existingID, &existingContent, &existingMode, &status)
	if err == nil {
		if existingContent != req.Content || existingMode != req.Mode {
			writeError(w, 409, "request id reused for different input")
			return
		}
		if runStatus != "running" && (status == "pending" || status == "delivering") {
			status = "failed"
		}
		writeJSON(w, 200, map[string]any{"id": existingID, "status": status})
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 500, "input lookup failed")
		return
	}
	if runStatus != "running" {
		writeError(w, 409, "run has ended")
		return
	}
	var ready bool
	err = tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM kun_run_input_capability WHERE task_id=$1 AND expires_at>now())`, task.ID).Scan(&ready)
	if err != nil || !ready {
		writeError(w, 412, "run does not support live input")
		return
	}
	id := dbid.NewV7()
	_, err = tx.Exec(r.Context(), `INSERT INTO kun_run_input(id,task_id,author_id,client_request_id,mode,content) VALUES($1,$2,$3,$4,$5,$6)`, id, task.ID, parseUUID(user), requestID, req.Mode, req.Content)
	if err == nil && chat.ID.Valid {
		_, err = tx.Exec(r.Context(), `INSERT INTO chat_message(id,chat_session_id,role,content,task_id) VALUES($1,$2,'user',$3,$4)`, id, chat.ID, req.Content, task.ID)
	}
	if err != nil {
		writeError(w, 500, "input could not be saved")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeError(w, 500, "input commit failed")
		return
	}
	if chat.ID.Valid {
		h.publishChat(protocol.EventChatMessage, uuidToString(chat.WorkspaceID), "member", user, uuidToString(chat.ID), protocol.ChatMessagePayload{ChatSessionID: uuidToString(chat.ID), MessageID: uuidToString(id), Role: "user", Content: req.Content})
	}
	writeJSON(w, 201, map[string]any{"id": uuidToString(id), "status": "pending"})
}

func (h *Handler) KunClaimRunInput(w http.ResponseWriter, r *http.Request) {
	if !kunInputGate(w) {
		return
	}
	taskID := chi.URLParam(r, "taskId")
	if _, ok := h.requireDaemonTaskAccess(w, r, taskID); !ok {
		return
	}
	tx, err := h.TxStarter.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "input claim failed")
		return
	}
	defer tx.Rollback(r.Context())
	var locked pgtype.UUID
	err = tx.QueryRow(r.Context(), `SELECT id FROM agent_task_queue WHERE id=$1 AND status='running' FOR UPDATE`, parseUUID(taskID)).Scan(&locked)
	if err != nil {
		writeJSON(w, 200, map[string]any{})
		return
	}
	_, err = tx.Exec(r.Context(), `INSERT INTO kun_run_input_capability(task_id,expires_at) VALUES($1,now()+interval '10 seconds') ON CONFLICT(task_id) DO UPDATE SET expires_at=EXCLUDED.expires_at`, locked)
	if err != nil {
		writeError(w, 500, "input capability failed")
		return
	}
	var id, content, mode string
	err = tx.QueryRow(r.Context(), `UPDATE kun_run_input SET status='delivering' WHERE id=(SELECT id FROM kun_run_input WHERE task_id=$1 AND status='pending' AND NOT EXISTS(SELECT 1 FROM kun_run_input active WHERE active.task_id=$1 AND active.status='delivering') ORDER BY created_at,id LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING id,content,mode`, locked).Scan(&id, &content, &mode)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 500, "input claim failed")
		return
	}
	if tx.Commit(r.Context()) != nil {
		writeError(w, 500, "input claim commit failed")
		return
	}
	writeJSON(w, 200, map[string]any{"id": id, "content": content, "mode": mode})
}
func (h *Handler) KunAckRunInput(w http.ResponseWriter, r *http.Request) {
	if !kunInputGate(w) {
		return
	}
	taskID := chi.URLParam(r, "taskId")
	if _, ok := h.requireDaemonTaskAccess(w, r, taskID); !ok {
		return
	}
	var req struct {
		ID        string `json:"id"`
		Delivered bool   `json:"delivered"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeError(w, 400, "invalid receipt")
		return
	}
	id, ok := parseUUIDOrBadRequest(w, req.ID, "id")
	if !ok {
		return
	}
	status := "failed"
	if req.Delivered {
		status = "delivered"
	}
	tag, err := h.DB.Exec(r.Context(), `UPDATE kun_run_input SET status=$3,failure_reason=CASE WHEN $3='failed' THEN 'provider_rejected' END WHERE id=$1 AND task_id=$2 AND status='delivering'`, id, parseUUID(taskID), status)
	if err != nil {
		writeError(w, 500, "receipt failed")
		return
	}
	if tag.RowsAffected() == 0 {
		writeError(w, 409, "input already settled")
		return
	}
	writeJSON(w, 200, map[string]any{"status": status})
}
