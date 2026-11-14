package handler

import (
	"encoding/json"
	"fmt"
	"github.com/go-chi/chi/v5"
	"github.com/multica-ai/multica/server/internal/kunpatch/logexport"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"net/http"
	"os"
	"strconv"
	"time"
)

func init() {
	KunRegisterRoutes(KunScopeWorkspace, func(r chi.Router, h *Handler, _ KunRouteDeps) {
		r.Get("/kun/log-export/config", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, 200, map[string]bool{"enabled": os.Getenv("MULTICA_KUN_LOG_EXPORT") == "1"})
		})
		r.Get("/tasks/{taskId}/logs/export", h.KunExportTaskLogs)
	})
}

// KunExportTaskLogs returns a local download; it never pushes to a remote repo.
func (h *Handler) KunExportTaskLogs(w http.ResponseWriter, r *http.Request) {
	if os.Getenv("MULTICA_KUN_LOG_EXPORT") != "1" {
		http.NotFound(w, r)
		return
	}
	id, ok := parseUUIDOrBadRequest(w, chi.URLParam(r, "taskId"), "task_id")
	if !ok {
		return
	}
	task, err := h.Queries.GetAgentTask(r.Context(), id)
	if err != nil {
		writeError(w, 404, "task not found")
		return
	}
	workspaceID, err := h.TaskService.ResolveTaskWorkspaceIDChecked(r.Context(), task)
	if err != nil {
		writeError(w, 500, "failed to load task")
		return
	}
	if workspaceID == "" || workspaceID != h.resolveWorkspaceID(r) {
		writeError(w, 404, "task not found")
		return
	}
	workspaceChatRead := h.kunCanReadChatTask(r, workspaceID, task.ChatSessionID)
	if !workspaceChatRead && !h.requireTaskVisible(w, r, workspaceID, task, 404, "task not found") {
		return
	}
	if task.ChatSessionID.Valid && !workspaceChatRead {
		chat, err := h.Queries.GetChatSession(r.Context(), task.ChatSessionID)
		if err != nil || uuidToString(chat.CreatorID) != requestUserID(r) {
			writeError(w, 404, "task not found")
			return
		}
	}
	scope := r.URL.Query().Get("scope")
	if scope == "" {
		scope = "run"
	}
	hours := 0
	if raw := r.URL.Query().Get("hours"); raw != "" {
		hours, err = strconv.Atoi(raw)
		if err != nil {
			writeError(w, 400, "invalid hours")
			return
		}
	}
	if scope != "run" && scope != "task" && scope != "hours" || scope == "hours" && (hours < 1 || hours > 720) || scope != "hours" && hours != 0 {
		writeError(w, 400, "invalid export scope or hours")
		return
	}
	runs := []db.AgentTaskQueue{task}
	if scope != "run" {
		if !task.IssueID.Valid {
			writeError(w, 400, "wider scope requires an issue run")
			return
		}
		runs, err = h.Queries.ListTasksByIssue(r.Context(), task.IssueID)
		if err != nil {
			writeError(w, 500, "failed to load runs")
			return
		}
	}
	now := time.Now().UTC()
	cutoff := now.Add(-time.Duration(hours) * time.Hour)
	entries := []map[string]any{}
	runViews := []map[string]any{}
	environments := []map[string]string{}
	seenAgents := map[string]bool{}
	truncated := false
	for _, run := range runs {
		if !workspaceChatRead && !h.requireTaskVisible(w, r, workspaceID, run, 404, "task not found") {
			return
		}
		agentID := uuidToString(run.AgentID)
		if !seenAgents[agentID] {
			seenAgents[agentID] = true
			agent, err := h.Queries.GetAgent(r.Context(), run.AgentID)
			if err != nil {
				writeError(w, 500, "failed to load redaction environment")
				return
			}
			env := map[string]string{}
			if len(agent.CustomEnv) > 0 && json.Unmarshal(agent.CustomEnv, &env) != nil {
				writeError(w, 500, "failed to load redaction environment")
				return
			}
			environments = append(environments, env)
		}
		runViews = append(runViews, map[string]any{"id": uuidToString(run.ID), "agent_id": agentID, "status": run.Status, "error": run.Error.String, "failure_reason": run.FailureReason.String})
		tx, err := h.TxStarter.Begin(r.Context())
		if err != nil {
			writeError(w, 500, "failed to read logs")
			return
		}
		rows, err := tx.Query(r.Context(), `SELECT seq,type,tool,content,input,output,created_at,output_truncated FROM task_message WHERE task_id=$1 AND ($2::boolean=false OR created_at >= $3) ORDER BY seq LIMIT $4`, run.ID, scope == "hours", cutoff, 20001-len(entries))
		if err != nil {
			tx.Rollback(r.Context())
			writeError(w, 500, "failed to read logs")
			return
		}
		for rows.Next() {
			var message db.TaskMessage
			if err := rows.Scan(&message.Seq, &message.Type, &message.Tool, &message.Content, &message.Input, &message.Output, &message.CreatedAt, &message.OutputTruncated); err != nil {
				rows.Close()
				tx.Rollback(r.Context())
				writeError(w, 500, "failed to read logs")
				return
			}
			var input any
			if len(message.Input) > 0 && json.Unmarshal(message.Input, &input) != nil {
				input = "[INVALID JSON INPUT]"
			}
			entries = append(entries, map[string]any{"task_id": uuidToString(run.ID), "seq": message.Seq, "type": message.Type, "tool": message.Tool.String, "content": message.Content.String, "input": input, "output": message.Output.String, "at": message.CreatedAt.Time.UTC().Format(time.RFC3339), "output_truncated": message.OutputTruncated.Valid && message.OutputTruncated.Bool})
		}
		rowsErr := rows.Err()
		rows.Close()
		tx.Rollback(r.Context())
		if rowsErr != nil {
			writeError(w, 500, "failed to read logs")
			return
		}
		if len(entries) > 20000 {
			entries = entries[:20000]
			truncated = true
			break
		}
	}
	bundle := map[string]any{"format": "multica.log-export", "version": 1, "generated_at": now.Format(time.RFC3339), "task_id": uuidToString(task.ID), "scope": scope, "hours": hours, "runs": runViews, "run_count": len(runViews), "entries": entries, "entry_count": len(entries), "truncated": truncated, "redaction": map[string]any{"pattern_rules": true, "known_environment_values": true}}
	body, err := logexport.Marshal(bundle, environments)
	if err != nil {
		writeError(w, 500, "failed to build log export")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="log-export-%s.json"`, uuidToString(task.ID)))
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(200)
	_, _ = w.Write(body)
}
