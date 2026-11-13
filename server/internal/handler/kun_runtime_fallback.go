package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

type kunFallbackKey struct{}

func init() {
	KunRegisterRoutes(KunScopeWorkspace, func(r chi.Router, h *Handler, _ KunRouteDeps) {
		r.Post("/agents/{id}/fallback-runtime", h.KunSwitchFallbackRuntime)
	})
}

// KunSwitchFallbackRuntime is an explicit emergency switch. Official UpdateAgent
// owns permissions, binding transactions, moving queued work, and notifications.
// Running tasks remain on their original runtime; they are never duplicated.
func (h *Handler) KunSwitchFallbackRuntime(w http.ResponseWriter, r *http.Request) {
	if os.Getenv("MULTICA_KUN_RUNTIME_FALLBACK") != "1" {
		http.NotFound(w, r)
		return
	}
	var req struct {
		PrimaryRuntimeID string `json:"primary_runtime_id"`
		RuntimeID        string `json:"runtime_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	primary, ok := parseUUIDOrBadRequest(w, req.PrimaryRuntimeID, "primary_runtime_id")
	if !ok {
		return
	}
	if _, ok := parseUUIDOrBadRequest(w, req.RuntimeID, "runtime_id"); !ok {
		return
	}
	body, _ := json.Marshal(map[string]string{"runtime_id": req.RuntimeID})
	forward := r.Clone(context.WithValue(r.Context(), kunFallbackKey{}, primary))
	forward.Body = io.NopCloser(bytes.NewReader(body))
	forward.ContentLength = int64(len(body))
	h.UpdateAgent(w, forward)
}

// Called inside the official binding transaction after locking the agent, so
// a stale emergency request cannot switch an agent that has already moved.
func (h *Handler) kunCheckFallbackBinding(w http.ResponseWriter, r *http.Request, q *db.Queries, current db.Agent, target db.AgentRuntime) bool {
	expected, fallback := r.Context().Value(kunFallbackKey{}).(pgtype.UUID)
	if !fallback {
		return true
	}
	if current.RuntimeID != expected {
		writeError(w, http.StatusConflict, "primary runtime changed; reload before switching")
		return false
	}
	primary, err := q.GetAgentRuntimeForWorkspace(r.Context(), db.GetAgentRuntimeForWorkspaceParams{
		ID: current.RuntimeID, WorkspaceID: current.WorkspaceID,
	})
	if err != nil {
		writeError(w, http.StatusConflict, "primary runtime is unavailable; use the normal runtime binding interface")
		return false
	}
	if primary.ID == target.ID || !primary.OwnerID.Valid || !target.OwnerID.Valid || primary.OwnerID != target.OwnerID || primary.Provider != target.Provider {
		writeError(w, http.StatusBadRequest, "fallback must be a different runtime of the same owner and provider")
		return false
	}
	return true
}
