package handler

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"

	"github.com/go-chi/chi/v5"
)

type kunAccountReportRow struct {
	CLI          string `json:"cli"`
	Account      int    `json:"account"`
	Home         string `json:"home"`
	SignedIn     bool   `json:"signed_in"`
	QuotaResetAt int64  `json:"quota_reset_at"`
	ExhaustedAt  int64  `json:"exhausted_at"`
}

func init() {
	KunRegisterRoutes(KunScopePublic, func(r chi.Router, h *Handler, _ KunRouteDeps) {
		r.Get("/api/kun/accounts/config", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, map[string]bool{"enabled": os.Getenv("MULTICA_KUN_ACCOUNT_SWITCH") == "1"})
		})
	})
	KunRegisterRoutes(KunScopeDaemon, func(r chi.Router, h *Handler, _ KunRouteDeps) {
		r.Post("/runtimes/{runtimeId}/kun-accounts", h.kunReportAccounts)
	})
}
func (h *Handler) kunReportAccounts(w http.ResponseWriter, r *http.Request) {
	if os.Getenv("MULTICA_KUN_ACCOUNT_SWITCH") != "1" {
		writeError(w, 404, "account switching is disabled")
		return
	}
	rt, ok := h.requireDaemonRuntimeAccess(w, r, chi.URLParam(r, "runtimeId"))
	if !ok {
		return
	}
	var req struct {
		Accounts []kunAccountReportRow `json:"accounts"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32768)
	if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Accounts) > 64 {
		writeError(w, 400, "invalid account report")
		return
	}
	for _, row := range req.Accounts {
		if (row.CLI != "claude" && row.CLI != "dsh") || row.Account < 1 || row.Account > 32 || !filepath.IsAbs(row.Home) {
			writeError(w, 400, "unsupported account")
			return
		}
	}
	if req.Accounts == nil {
		req.Accounts = []kunAccountReportRow{}
	}
	raw, _ := json.Marshal(req.Accounts)
	_, err := h.DB.Exec(r.Context(), `UPDATE agent_runtime SET metadata=COALESCE(metadata,'{}'::jsonb)||jsonb_build_object('kun_account_switch',true,'agent_accounts',$1::jsonb) WHERE id=$2 AND workspace_id=$3`, raw, rt.ID, rt.WorkspaceID)
	if err != nil {
		writeError(w, 500, "failed to record account report")
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
