package handler

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/multica-ai/multica/server/internal/projectaccess"
	"github.com/multica-ai/multica/server/internal/util"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// D21 installations enforce this independently of the chat read feature flag.
// Missing/inaccessible history on an upgraded database must deny writes.
func (h *Handler) kunHistoricalWrite(w http.ResponseWriter, r *http.Request, workspaceID string, kind string, id pgtype.UUID, management bool) bool {
	if !id.Valid {
		return true
	}
	if h.DB == nil {
		writeError(w, http.StatusInternalServerError, "write authorization unavailable")
		return false
	}
	var upgraded bool
	if err := h.DB.QueryRow(r.Context(), "SELECT to_regnamespace('kun_d21') IS NOT NULL").Scan(&upgraded); err != nil {
		writeError(w, http.StatusInternalServerError, "write authorization unavailable")
		return false
	}
	if !upgraded {
		return true
	}
	ws, err := util.ParseUUID(workspaceID)
	if err != nil {
		writeError(w, http.StatusForbidden, "write access denied")
		return false
	}
	var historical bool
	if err := h.DB.QueryRow(r.Context(), "SELECT kun_d21_write.historical($1,$2,$3)", ws, kind, id).Scan(&historical); err != nil {
		writeError(w, http.StatusInternalServerError, "write authorization unavailable")
		return false
	}
	if !historical {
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
		agent, lookupErr := h.Queries.GetAgent(r.Context(), agentUUID)
		if lookupErr != nil || agent.WorkspaceID != ws {
			writeError(w, http.StatusForbidden, "write access denied")
			return false
		}
		principals = projectaccess.RunPrincipals(task, agent.OwnerID)
	} else if userErr != nil {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return false
	}
	for _, principal := range principals {
		var allowed bool
		err = h.DB.QueryRow(r.Context(), "SELECT kun_d21_write.allowed($1,$2,$3,$4,$5)", ws, kind, id, principal, management).Scan(&allowed)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "write authorization unavailable")
			return false
		}
		if !allowed {
			writeError(w, http.StatusForbidden, "write access denied")
			return false
		}
	}
	return true
}

type kunReadIntentKey struct{}

// Only audited read/personal-state handlers set this context value; it never
// comes from a header or a client-provided route name.
func kunReadIntent(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), kunReadIntentKey{}, true))
}

func kunMutation(r *http.Request) bool {
	if read, _ := r.Context().Value(kunReadIntentKey{}).(bool); read {
		return false
	}
	return r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions
}

func (h *Handler) kunHistoricalIssueRequest(w http.ResponseWriter, r *http.Request, workspaceID string, id pgtype.UUID) bool {
	return !kunMutation(r) || h.kunHistoricalWrite(w, r, workspaceID, "issue", id, false)
}

func (h *Handler) kunHistoricalProjectRequest(w http.ResponseWriter, r *http.Request, workspaceID string, id pgtype.UUID) bool {
	return !kunMutation(r) || h.kunHistoricalWrite(w, r, workspaceID, "project", id, false)
}

func (h *Handler) kunHistoricalProject(r *http.Request, project db.Project) (bool, error) {
	if h.DB == nil {
		return false, errors.New("write authorization unavailable")
	}
	var upgraded, historical bool
	if err := h.DB.QueryRow(r.Context(), "SELECT to_regnamespace('kun_d21') IS NOT NULL").Scan(&upgraded); err != nil || !upgraded {
		return false, err
	}
	err := h.DB.QueryRow(r.Context(), "SELECT kun_d21_write.historical($1,'project',$2)", project.WorkspaceID, project.ID).Scan(&historical)
	return historical, err
}

func (h *Handler) kunCanManageProjectAccess(r *http.Request, member db.Member, project db.Project) bool {
	ok, err := h.kunCanManageProjectAccessE(r, member, project)
	return err == nil && ok
}

// kunCanManageProjectAccessE layers the retained D21 grants over the official
// project access manager check (kunpatch, ported to v0.17.0).
func (h *Handler) kunCanManageProjectAccessE(r *http.Request, member db.Member, project db.Project) (bool, error) {
	official, err := h.canManageProjectAccess(r.Context(), member, project)
	if err != nil {
		return false, err
	}
	historical, err := h.kunHistoricalProject(r, project)
	if err != nil {
		return false, err
	}
	if !historical {
		return official, nil
	}
	// Historical member leads retain membership management, but self-appointing
	// as lead after conversion cannot create a new historical capability.
	if !official && !(member.Role == "member" && project.LeadType.String == "member" && project.LeadID == member.UserID) {
		return false, nil
	}
	var allowed bool
	err = h.DB.QueryRow(r.Context(), "SELECT kun_d21_write.allowed($1,'project',$2,$3,true)", project.WorkspaceID, project.ID, member.UserID).Scan(&allowed)
	return err == nil && allowed, nil
}

// A new private container must not hide a retained issue from the workspace.
func (h *Handler) kunHistoricalDestination(w http.ResponseWriter, r *http.Request, ws, issueID, projectID pgtype.UUID) bool {
	if !projectID.Valid {
		return true
	}
	var restricted bool
	err := h.DB.QueryRow(r.Context(), `SELECT to_regnamespace('kun_d21') IS NOT NULL AND EXISTS(SELECT 1 FROM public.project WHERE workspace_id=$1 AND id=$2 AND visibility='private')`, ws, projectID).Scan(&restricted)
	if err == nil && restricted {
		err = h.DB.QueryRow(r.Context(), `SELECT kun_d21_write.historical($1,'issue',$2)`, ws, issueID).Scan(&restricted)
	}
	if err != nil {
		writeError(w, 500, "write authorization unavailable")
		return false
	}
	if restricted {
		writeError(w, 403, "historical issues must remain workspace-visible")
		return false
	}
	return true
}

func (h *Handler) kunProjectKeepsHistoricalReads(r *http.Request, project db.Project) (bool, error) {
	if h.DB == nil {
		return false, errors.New("write authorization unavailable")
	}
	var upgraded, protected bool
	if err := h.DB.QueryRow(r.Context(), `SELECT to_regnamespace('kun_d21') IS NOT NULL`).Scan(&upgraded); err != nil || !upgraded {
		return false, err
	}
	err := h.DB.QueryRow(r.Context(), `SELECT kun_d21_write.historical($1,'project',$2) OR EXISTS(SELECT 1 FROM public.issue WHERE workspace_id=$1 AND project_id=$2 AND kun_d21_write.historical($1,'issue',id))`, project.WorkspaceID, project.ID).Scan(&protected)
	return protected, err
}

// Workflow remapping updates issues as well as project metadata.
func (h *Handler) kunHistoricalProjectContents(w http.ResponseWriter, r *http.Request, project db.Project) bool {
	return h.kunHistoricalIssueRows(w, r, project.WorkspaceID, project.ID, "SELECT id FROM public.issue WHERE workspace_id=$1 AND project_id=$2")
}

func (h *Handler) kunHistoricalDeleteEffects(w http.ResponseWriter, r *http.Request, issue db.Issue) bool {
	return h.kunHistoricalIssueRows(w, r, issue.WorkspaceID, issue.ID, "SELECT id FROM public.issue WHERE workspace_id=$1 AND (parent_issue_id=$2 OR duplicate_of_issue_id=$2)")
}

func (h *Handler) kunHistoricalIssueRows(w http.ResponseWriter, r *http.Request, ws, id pgtype.UUID, query string) bool {
	rows, err := h.DB.Query(r.Context(), query, ws, id)
	if err != nil {
		writeError(w, 500, "write authorization unavailable")
		return false
	}
	var ids []pgtype.UUID
	for rows.Next() {
		var id pgtype.UUID
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	rowErr := rows.Err()
	rows.Close()
	if err != nil || rowErr != nil {
		writeError(w, 500, "write authorization unavailable")
		return false
	}
	for _, id := range ids {
		if !h.kunHistoricalWrite(w, r, uuidToString(ws), "issue", id, false) {
			return false
		}
	}
	return true
}
