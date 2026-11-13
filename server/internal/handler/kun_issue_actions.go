package handler

import (
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"unicode"

	"github.com/go-chi/chi/v5"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

func init() {
	KunRegisterRoutes(KunScopeWorkspace, func(r chi.Router, h *Handler, _ KunRouteDeps) {
		r.Get("/kun/issue-actions/config", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, map[string]bool{"enabled": kunIssueActionsEnabled()})
		})
		r.Get("/kun/issue-actions/similar", h.KunSimilarIssues)
	})
}

func kunIssueActionsEnabled() bool { return os.Getenv("MULTICA_KUN_ISSUE_ACTIONS") == "1" }

type kunSimilarIssue struct {
	ID         string  `json:"id"`
	Identifier string  `json:"identifier"`
	Title      string  `json:"title"`
	Score      float64 `json:"score"`
}

func kunTitleGrams(value string) map[string]bool {
	var normalized []rune
	for _, ch := range strings.ToLower(value) {
		if unicode.IsLetter(ch) || unicode.IsDigit(ch) {
			normalized = append(normalized, ch)
		}
	}
	grams := map[string]bool{}
	if len(normalized) == 1 {
		grams[string(normalized)] = true
	}
	for i := 1; i < len(normalized); i++ {
		grams[string(normalized[i-1:i+1])] = true
	}
	return grams
}

func kunTitleSimilarity(a, b string) float64 {
	left, right := kunTitleGrams(a), kunTitleGrams(b)
	if len(left) == 0 || len(right) == 0 {
		return 0
	}
	overlap := 0
	for gram := range left {
		if right[gram] {
			overlap++
		}
	}
	return 2 * float64(overlap) / float64(len(left)+len(right))
}

// KunSimilarIssues uses the official project visibility gate before reading titles.
// Suggestions are advisory and never reject otherwise valid issue creation.
func (h *Handler) KunSimilarIssues(w http.ResponseWriter, r *http.Request) {
	if !kunIssueActionsEnabled() {
		http.NotFound(w, r)
		return
	}
	ws, ok := parseUUIDOrBadRequest(w, h.resolveWorkspaceID(r), "workspace_id")
	if !ok {
		return
	}
	projectID, ok := parseUUIDOrBadRequest(w, r.URL.Query().Get("project_id"), "project_id")
	if !ok {
		return
	}
	title := strings.TrimSpace(r.URL.Query().Get("title"))
	if len([]rune(title)) < 3 || len([]rune(title)) > 500 {
		writeError(w, 400, "title must contain 3 to 500 characters")
		return
	}
	if _, err := h.Queries.GetProjectInWorkspace(r.Context(), db.GetProjectInWorkspaceParams{ID: projectID, WorkspaceID: ws}); err != nil {
		writeError(w, 404, "project not found")
		return
	}
	if !h.requireProjectVisible(w, r, uuidToString(ws), projectID, 404, "project not found") {
		return
	}
	terminal, err := h.terminalIssueStatusKeys(r.Context(), ws)
	if err != nil {
		writeError(w, 500, "failed to resolve status categories")
		return
	}
	tx, err := h.TxStarter.Begin(r.Context())
	if err != nil {
		writeError(w, 500, "failed to read similar issues")
		return
	}
	defer tx.Rollback(r.Context())
	rows, err := tx.Query(r.Context(), `SELECT id::text, number, title FROM issue WHERE workspace_id=$1 AND project_id=$2 AND NOT (status=ANY($3::text[])) ORDER BY updated_at DESC LIMIT 500`, ws, projectID, terminal)
	if err != nil {
		writeError(w, 500, "failed to read similar issues")
		return
	}
	defer rows.Close()
	prefix := h.getIssuePrefix(r.Context(), ws)
	candidates := []kunSimilarIssue{}
	for rows.Next() {
		var candidate kunSimilarIssue
		var number int32
		if err := rows.Scan(&candidate.ID, &number, &candidate.Title); err != nil {
			writeError(w, 500, "failed to read similar issues")
			return
		}
		candidate.Score = kunTitleSimilarity(title, candidate.Title)
		candidate.Identifier = fmt.Sprintf("%s-%d", prefix, number)
		if candidate.Score >= 0.45 {
			candidates = append(candidates, candidate)
		}
	}
	if rows.Err() != nil {
		writeError(w, 500, "failed to read similar issues")
		return
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].Score > candidates[j].Score })
	if len(candidates) > 5 {
		candidates = candidates[:5]
	}
	writeJSON(w, 200, map[string]any{"candidates": candidates})
}
