package handler

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/multica-ai/multica/server/internal/issuestatus"
)

func kunProgressEnabled() bool { return os.Getenv("MULTICA_KUN_PROGRESS_TITLE") == "1" }

// Paths are absolute: the official workspace group registers /api/... itself.
// The web proxy only forwards /api/*, so the config probe lives there too.
func init() {
	KunRegisterRoutes(KunScopePublic, func(r chi.Router, h *Handler, _ KunRouteDeps) {
		r.Get("/api/kun/progress/config", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, map[string]bool{"enabled": kunProgressEnabled()})
		})
	})
	KunRegisterRoutes(KunScopeWorkspace, func(r chi.Router, h *Handler, _ KunRouteDeps) {
		r.Get("/api/issues/{id}/progress", h.KunProgressTitle)
		r.Post("/api/issues/{id}/progress", h.KunProgressTitle)
		r.Get("/api/chat/sessions/{sessionId}/progress", h.KunProgressTitle)
		r.Post("/api/chat/sessions/{sessionId}/progress", h.KunProgressTitle)
	})
}

type kunProgressLine struct {
	Text       string `json:"text"`
	Source     string `json:"source"`
	Tone       string `json:"tone"`
	AuthorType string `json:"author_type"`
	AuthorID   string `json:"author_id"`
	UpdatedAt  string `json:"updated_at"`
}

type kunProgressResponse struct {
	Current  *kunProgressLine  `json:"current"`
	Progress []kunProgressLine `json:"progress"`
}

func kunDecodeProgress(w http.ResponseWriter, r *http.Request, defaultTone string) (kunProgressLine, bool) {
	var input struct {
		Text string `json:"text"`
		Tone string `json:"tone"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	if err := decoder.Decode(&input); err != nil {
		writeError(w, 400, "invalid progress body")
		return kunProgressLine{}, false
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		writeError(w, 400, "expected one JSON object")
		return kunProgressLine{}, false
	}
	if len([]rune(input.Text)) > 1000 {
		writeError(w, 400, "progress text is too long")
		return kunProgressLine{}, false
	}
	text := []rune(strings.Join(strings.Fields(input.Text), " "))
	if len(text) == 0 {
		writeError(w, 400, "progress text is required")
		return kunProgressLine{}, false
	}
	if len(text) > 500 {
		text = text[:500]
	}
	tone := strings.ToLower(strings.TrimSpace(input.Tone))
	if tone == "" {
		tone = defaultTone
	}
	switch tone {
	case "working", "waiting", "stuck", "done":
	default:
		writeError(w, 400, "tone must be working, waiting, stuck, or done")
		return kunProgressLine{}, false
	}
	return kunProgressLine{Text: strings.TrimSpace(string(text)), Tone: tone, Source: "agent"}, true
}

func kunProgressTone(status string) string {
	switch status {
	case issuestatus.Done, issuestatus.Cancelled:
		return "done"
	case issuestatus.Blocked:
		return "stuck"
	case issuestatus.InReview:
		return "waiting"
	default:
		return "working"
	}
}

// KunProgressTitle uses the official resource loaders before every read/write.
// Table identifiers below are constants selected here, never request input.
func (h *Handler) KunProgressTitle(w http.ResponseWriter, r *http.Request) {
	if !kunProgressEnabled() {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	var id, workspaceID pgtype.UUID
	table, history, foreignKey, tone := "issue", "issue_progress", "issue_id", "working"
	if strings.Contains(r.URL.Path, "/chat/sessions/") {
		userID, ok := requireUserID(w, r)
		if !ok {
			return
		}
		gate := h.gateChatSessionForUser
		if r.Method == http.MethodGet && kunWorkspaceChatReadEnabled() {
			gate = h.kunGateChatRead
		}
		session, ok := gate(w, r, userID, h.resolveWorkspaceID(r), chi.URLParam(r, "sessionId"))
		if !ok {
			return
		}
		id, workspaceID = session.ID, session.WorkspaceID
		table, history, foreignKey = "chat_session", "chat_session_progress", "chat_session_id"
	} else {
		issue, ok := h.loadIssueForUser(w, r, chi.URLParam(r, "id"))
		if !ok {
			return
		}
		id, workspaceID = issue.ID, issue.WorkspaceID
		tone = kunProgressTone(issuestatus.Effective(r.Context(), h.Queries, workspaceID, issue.Status))
	}
	if r.Method == http.MethodPost {
		userID, ok := requireUserID(w, r)
		if !ok {
			return
		}
		entry, ok := kunDecodeProgress(w, r, tone)
		if !ok {
			return
		}
		entry.AuthorType, entry.AuthorID = h.resolveActor(r, userID, uuidToString(workspaceID))
		tx, err := h.TxStarter.Begin(r.Context())
		if err != nil {
			writeError(w, 500, "failed to begin progress update")
			return
		}
		defer tx.Rollback(r.Context())
		var at time.Time
		err = tx.QueryRow(r.Context(), fmt.Sprintf(`UPDATE %s SET progress_text=$3, progress_source=$4, progress_tone=$5, progress_author_type=$6, progress_author_id=$7, progress_updated_at=clock_timestamp() WHERE id=$1 AND workspace_id=$2 RETURNING progress_updated_at`, table), id, workspaceID, entry.Text, entry.Source, entry.Tone, entry.AuthorType, parseUUID(entry.AuthorID)).Scan(&at)
		if err == nil {
			_, err = tx.Exec(r.Context(), fmt.Sprintf(`INSERT INTO %s (workspace_id,%s,text,source,tone,author_type,author_id,created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, history, foreignKey), workspaceID, id, entry.Text, entry.Source, entry.Tone, entry.AuthorType, parseUUID(entry.AuthorID), at)
		}
		if err == nil {
			err = tx.Commit(r.Context())
		}
		if err != nil {
			writeError(w, 500, "failed to save progress")
			return
		}
		entry.UpdatedAt = at.UTC().Format(time.RFC3339Nano)
		writeJSON(w, http.StatusOK, kunProgressResponse{Current: &entry, Progress: []kunProgressLine{}})
		return
	}
	limit := 1
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			writeError(w, 400, "limit must be between 1 and 100")
			return
		}
		limit = n
	}
	response := kunProgressResponse{Progress: []kunProgressLine{}}
	var current kunProgressLine
	var author pgtype.UUID
	var at pgtype.Timestamptz
	err := h.DB.QueryRow(r.Context(), fmt.Sprintf(`SELECT progress_text,progress_source,progress_tone,progress_author_type,progress_author_id,progress_updated_at FROM %s WHERE id=$1 AND workspace_id=$2`, table), id, workspaceID).Scan(&current.Text, &current.Source, &current.Tone, &current.AuthorType, &author, &at)
	if err != nil {
		writeError(w, 500, "failed to read progress")
		return
	}
	if current.Text != "" {
		current.AuthorID, current.UpdatedAt = uuidToString(author), timestampToString(at)
		response.Current = &current
	}
	if limit > 1 {
		rows, err := h.DB.Query(r.Context(), fmt.Sprintf(`SELECT text,source,tone,author_type,author_id,created_at FROM %s WHERE %s=$1 AND workspace_id=$2 ORDER BY created_at DESC,id DESC LIMIT $3`, history, foreignKey), id, workspaceID, limit)
		if err != nil {
			writeError(w, 500, "failed to list progress history")
			return
		}
		defer rows.Close()
		for rows.Next() {
			var line kunProgressLine
			if err := rows.Scan(&line.Text, &line.Source, &line.Tone, &line.AuthorType, &author, &at); err != nil {
				writeError(w, 500, "failed to decode progress")
				return
			}
			line.AuthorID, line.UpdatedAt = uuidToString(author), timestampToString(at)
			response.Progress = append(response.Progress, line)
		}
		if rows.Err() != nil {
			writeError(w, 500, "failed to list progress history")
			return
		}
	}
	writeJSON(w, http.StatusOK, response)
}
