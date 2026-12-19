package handler

import (
	"encoding/json"
	"net/http"
	"os"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/multica-ai/multica/server/internal/projectaccess"
	"github.com/multica-ai/multica/server/internal/util"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

func init() {
	KunRegisterRoutes(KunScopeWorkspace, func(r chi.Router, h *Handler, _ KunRouteDeps) {
		r.Get("/api/chat/sessions/{sessionId}/runs", h.KunListChatRuns)
	})
}

// Read expansion is deliberately separate from the official mutation gates.
// Auth middleware strips these identity headers before stamping trusted values.
func kunWorkspaceChatReadEnabled() bool {
	return os.Getenv("MULTICA_KUN_WORKSPACE_CHAT_READ") == "1"
}

func (h *Handler) kunWorkspaceChatReader(r *http.Request, workspaceID string) bool {
	if !kunWorkspaceChatReadEnabled() || r.Method != http.MethodGet ||
		r.Header.Get("X-Actor-Source") == "task_token" || r.Header.Get("X-Agent-ID") != "" || r.Header.Get("X-Task-ID") != "" {
		return false
	}
	user, err := util.ParseUUID(requestUserID(r))
	if err != nil {
		return false
	}
	workspace, err := util.ParseUUID(workspaceID)
	if err != nil {
		return false
	}
	member, err := h.Queries.GetMemberByUserAndWorkspace(r.Context(), db.GetMemberByUserAndWorkspaceParams{UserID: user, WorkspaceID: workspace})
	return err == nil && (member.Role == "member" || member.Role == "admin" || member.Role == "owner")
}

// kunChatProjectsHidden reports whether the reader may not see a chat because
// it belongs to a private project the reader cannot access. The creator keeps
// access to their own session. Official project-visibility rules apply.
func (h *Handler) kunChatProjectsHidden(r *http.Request, workspaceID string, creatorID pgtype.UUID, projectIDs []pgtype.UUID) (bool, error) {
	user, err := util.ParseUUID(requestUserID(r))
	if err != nil {
		return true, nil
	}
	if creatorID.Valid && creatorID == user {
		return false, nil
	}
	member, err := h.Queries.GetMemberByUserAndWorkspace(r.Context(), db.GetMemberByUserAndWorkspaceParams{UserID: user, WorkspaceID: parseUUID(workspaceID)})
	if err != nil {
		return true, nil
	}
	hidden, err := projectaccess.ForMember(r.Context(), h.Queries, member)
	if err != nil {
		return true, err
	}
	return !hidden.CanSeeProjects(projectIDs), nil
}

func (h *Handler) kunGateChatRead(w http.ResponseWriter, r *http.Request, userID, workspaceID, sessionID string) (db.ChatSession, bool) {
	if !h.kunWorkspaceChatReader(r, workspaceID) {
		return h.gatePublicChatSessionForUser(w, r, userID, workspaceID, sessionID)
	}
	id, ok := parseUUIDOrBadRequest(w, sessionID, "chat session id")
	if !ok {
		return db.ChatSession{}, false
	}
	// Legacy empty sessions and sessions whose agent is now absent remain readable.
	session, err := h.Queries.GetChatSessionInWorkspace(r.Context(), db.GetChatSessionInWorkspaceParams{ID: id, WorkspaceID: parseUUID(workspaceID)})
	if err != nil {
		writeError(w, http.StatusNotFound, "chat session not found")
		return db.ChatSession{}, false
	}
	projects, err := h.kunSessionProjectIDs(r, session.ID, session.ProjectID)
	if err == nil {
		var hide bool
		hide, err = h.kunChatProjectsHidden(r, workspaceID, session.CreatorID, projects)
		if hide && err == nil {
			writeError(w, http.StatusNotFound, "chat session not found")
			return db.ChatSession{}, false
		}
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to resolve project access")
		return db.ChatSession{}, false
	}
	return session, true
}

func (h *Handler) kunCanReadChatTask(r *http.Request, workspaceID string, sessionID pgtype.UUID) bool {
	if !sessionID.Valid || !h.kunWorkspaceChatReader(r, workspaceID) {
		return false
	}
	session, err := h.Queries.GetChatSessionInWorkspace(r.Context(), db.GetChatSessionInWorkspaceParams{ID: sessionID, WorkspaceID: parseUUID(workspaceID)})
	if err != nil {
		return false
	}
	projects, err := h.kunSessionProjectIDs(r, session.ID, session.ProjectID)
	if err != nil {
		return false
	}
	hide, err := h.kunChatProjectsHidden(r, workspaceID, session.CreatorID, projects)
	return err == nil && !hide
}

// kunListWorkspaceChats is a read-only projection; no migration or dual write.
func (h *Handler) kunListWorkspaceChats(w http.ResponseWriter, r *http.Request, workspaceID string) {
	rows, err := h.DB.Query(r.Context(), `
SELECT jsonb_build_object(
 'id', cs.id, 'workspace_id', cs.workspace_id, 'agent_id', cs.agent_id,
 'creator_id', cs.creator_id, 'project_id', cs.project_id,
 'title', cs.title, 'status', cs.status, 'created_at', cs.created_at, 'updated_at', cs.updated_at,
 'read_only', cs.creator_id::text <> $2,
 'pinned', cs.creator_id::text = $2 AND cs.pinned_at IS NOT NULL,
 'unread_count', CASE WHEN cs.creator_id::text = $2 AND cs.status = 'active' THEN
   (SELECT count(*) FROM chat_message m WHERE m.chat_session_id=cs.id AND m.role='assistant' AND m.created_at>cs.last_read_at) ELSE 0 END,
 'last_message', (SELECT jsonb_build_object('content',m.content,'role',m.role,'created_at',m.created_at,'failure_reason',m.failure_reason,'message_kind',m.message_kind)
   FROM chat_message m WHERE m.chat_session_id=cs.id AND m.message_kind NOT IN ('channel_command','onboarding_kickoff') ORDER BY m.created_at DESC,m.id DESC LIMIT 1)
)
FROM chat_session cs WHERE cs.workspace_id=$1 AND ($3 OR cs.status='active')
ORDER BY cs.updated_at DESC,cs.id`, parseUUID(workspaceID), requestUserID(r), r.URL.Query().Get("status") == "all")
	if err != nil {
		writeError(w, 500, "failed to list workspace chats")
		return
	}
	resp := []ChatSessionResponse{}
	for rows.Next() {
		var raw []byte
		var session ChatSessionResponse
		if err = rows.Scan(&raw); err == nil {
			err = json.Unmarshal(raw, &session)
		}
		if err != nil {
			break
		}
		session.HasUnread = session.UnreadCount > 0
		resp = append(resp, session)
	}
	rowsErr := rows.Err()
	rows.Close()
	if err != nil || rowsErr != nil || h.kunHydrateChatProjects(r, workspaceID, resp) != nil || h.hydrateChatSessionChannelMetadata(r.Context(), resp) != nil {
		writeError(w, 500, "failed to read workspace chats")
		return
	}
	if err := h.kunFilterHiddenChats(r, workspaceID, &resp); err != nil {
		writeError(w, 500, "failed to resolve project access")
		return
	}
	writeJSON(w, 200, resp)
}

// kunFilterHiddenChats drops sessions of private projects the reader cannot
// see (the creator always keeps their own sessions).
func (h *Handler) kunFilterHiddenChats(r *http.Request, workspaceID string, sessions *[]ChatSessionResponse) error {
	kept := (*sessions)[:0]
	for _, s := range *sessions {
		ids := make([]pgtype.UUID, 0, len(s.ProjectIDs))
		for _, id := range s.ProjectIDs {
			ids = append(ids, parseUUID(id))
		}
		hide, err := h.kunChatProjectsHidden(r, workspaceID, parseUUID(s.CreatorID), ids)
		if err != nil {
			return err
		}
		if !hide {
			kept = append(kept, s)
		}
	}
	*sessions = kept
	return nil
}

func (h *Handler) kunSessionProjectIDs(r *http.Request, sessionID, projectID pgtype.UUID) ([]pgtype.UUID, error) {
	one := []ChatSessionResponse{{ID: uuidToString(sessionID)}}
	if projectID.Valid {
		id := uuidToString(projectID)
		one[0].ProjectID = &id
	}
	if err := h.kunHydrateChatProjects(r, ctxWorkspaceID(r.Context()), one); err != nil {
		return nil, err
	}
	out := make([]pgtype.UUID, 0, len(one[0].ProjectIDs))
	for _, id := range one[0].ProjectIDs {
		out = append(out, parseUUID(id))
	}
	return out, nil
}

// The legacy association table is optional on clean official installs. When
// present it stays authoritative historical data; the patch never edits it.
func (h *Handler) kunHydrateChatProjects(r *http.Request, workspaceID string, sessions []ChatSessionResponse) error {
	if len(sessions) == 0 {
		return nil
	}
	byID := map[string]int{}
	ids := make([]pgtype.UUID, 0, len(sessions))
	for i := range sessions {
		byID[sessions[i].ID] = i
		ids = append(ids, parseUUID(sessions[i].ID))
		sessions[i].ProjectIDs = []string{}
		if sessions[i].ProjectID != nil {
			sessions[i].ProjectIDs = append(sessions[i].ProjectIDs, *sessions[i].ProjectID)
		}
	}
	var exists bool
	if err := h.DB.QueryRow(r.Context(), `SELECT to_regclass('public.chat_session_project') IS NOT NULL`).Scan(&exists); err != nil || !exists {
		return err
	}
	rows, err := h.DB.Query(r.Context(), `SELECT c.chat_session_id::text,c.project_id::text FROM chat_session_project c
JOIN project p ON p.id=c.project_id AND p.workspace_id=c.workspace_id
WHERE c.workspace_id=$1 AND c.chat_session_id=ANY($2::uuid[]) ORDER BY c.position,c.id`, parseUUID(workspaceID), ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var sessionID, projectID string
		if err := rows.Scan(&sessionID, &projectID); err != nil {
			return err
		}
		i := byID[sessionID]
		found := false
		for _, id := range sessions[i].ProjectIDs {
			found = found || id == projectID
		}
		if !found {
			sessions[i].ProjectIDs = append(sessions[i].ProjectIDs, projectID)
		}
	}
	return rows.Err()
}
