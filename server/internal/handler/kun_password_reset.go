package handler

// Patch 01-password-login: password reset with an audit row per reset.
//
//   - POST /auth/reset-password: forgot-password. Username + team 2FA code
//     (MULTICA_SIGNUP_TOTP_SECRET) + new password; no email involved, since
//     most self-host accounts carry a placeholder address. Off without the
//     2FA gate, because a username alone must not be enough.
//   - POST /api/workspaces/{id}/members/{memberId}/reset-password: a workspace
//     owner or admin issues a temporary password, returned exactly once.
//
// Existing sessions stay valid: UI JWTs are stateless and revoking PATs would
// silently stop the member's daemons. Only accounts in
// user_password_credential can be reset; the env bootstrap account lives in
// configuration.

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/multica-ai/multica/server/internal/logger"
	"golang.org/x/crypto/bcrypt"
)

const (
	kunPasswordResetMethodSelf  = "self"
	kunPasswordResetMethodAdmin = "admin"

	// Ambiguous glyphs (0/O, 1/l/I) are left out so a temporary password can
	// be read aloud or copied by hand.
	kunTempPasswordAlphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	kunTempPasswordLen      = 16

	// One answer for unknown username, wrong code and reused code.
	kunPasswordResetRejectedMessage = "invalid username or team 2FA code"
)

type KunPasswordResetRequest struct {
	Username    string `json:"username"`
	Totp        string `json:"totp"`
	NewPassword string `json:"new_password"`
}

type KunMemberPasswordResetResponse struct {
	UserID            string `json:"user_id"`
	Username          string `json:"username"`
	TemporaryPassword string `json:"temporary_password"`
}

type kunPasswordResetAudit struct {
	UserID      pgtype.UUID
	Method      string
	ActorUserID pgtype.UUID
	WorkspaceID pgtype.UUID
	ClientIP    string
}

func (h *Handler) KunPasswordReset(w http.ResponseWriter, r *http.Request) {
	creds, ok := kunPasswordAuthConfigured()
	if !ok {
		writeError(w, http.StatusNotFound, "password reset is not enabled")
		return
	}
	totpSecret, totpRequired := kunSignupTOTPSecret()
	if !totpRequired {
		writeError(w, http.StatusNotFound, "password reset is not enabled")
		return
	}

	var req KunPasswordResetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	username := strings.TrimSpace(req.Username)
	if username == "" || len(username) > kunMaxLoginUsernameLen || strings.TrimSpace(req.Totp) == "" {
		writeError(w, http.StatusBadRequest, "username, team 2FA code and new password are required")
		return
	}
	req.NewPassword = strings.TrimSpace(req.NewPassword)
	if !kunValidNewPassword(req.NewPassword) {
		writeError(w, http.StatusBadRequest, "password must be at least 8 characters and at most 72 bytes")
		return
	}

	now := time.Now()
	if _, ok := kunVerifySignupTOTP(totpSecret, req.Totp, now); !ok {
		writeError(w, http.StatusUnauthorized, kunPasswordResetRejectedMessage)
		return
	}
	if kunSecretEqual(username, creds.username) {
		writeError(w, http.StatusUnauthorized, kunPasswordResetRejectedMessage)
		return
	}
	rec, err := h.kunGetPasswordCredentialByUsername(r.Context(), h.DB, username)
	if err != nil {
		if isNotFound(err) {
			writeError(w, http.StatusUnauthorized, kunPasswordResetRejectedMessage)
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to reset password")
		return
	}

	err = h.kunApplyPasswordReset(r.Context(), rec.UserID, req.NewPassword, func(q dbExecutor) error {
		return kunConsumeSignupTOTP(r.Context(), q, totpSecret, req.Totp, now)
	}, kunPasswordResetAudit{
		UserID:   rec.UserID,
		Method:   kunPasswordResetMethodSelf,
		ClientIP: h.clientIPForRateLimit(r),
	})
	if err != nil {
		if errors.Is(err, errKunSignupTOTPRejected) {
			writeError(w, http.StatusUnauthorized, kunPasswordResetRejectedMessage)
			return
		}
		slog.Warn("password reset failed", append(logger.RequestAttrs(r), "error", err, "user_id", uuidToString(rec.UserID))...)
		writeError(w, http.StatusInternalServerError, "failed to reset password")
		return
	}
	slog.Info("password reset via team 2FA", append(logger.RequestAttrs(r), "user_id", uuidToString(rec.UserID))...)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) KunResetMemberPassword(w http.ResponseWriter, r *http.Request) {
	if isMachineCredentialActor(r) {
		writeError(w, http.StatusForbidden, "this endpoint is only available to human actors")
		return
	}
	if _, ok := kunPasswordAuthConfigured(); !ok {
		writeError(w, http.StatusNotFound, "password login is not enabled")
		return
	}
	workspaceID := workspaceIDFromURL(r, "id")
	requester, ok := h.workspaceMember(w, r, workspaceID)
	if !ok {
		return
	}
	if !roleAllowed(requester.Role, "owner", "admin") {
		writeError(w, http.StatusForbidden, "only a workspace owner or admin can reset passwords")
		return
	}
	memberUUID, ok := parseUUIDOrBadRequest(w, chi.URLParam(r, "memberId"), "member id")
	if !ok {
		return
	}
	target, err := h.Queries.GetMember(r.Context(), memberUUID)
	if err != nil || uuidToString(target.WorkspaceID) != uuidToString(requester.WorkspaceID) {
		writeError(w, http.StatusNotFound, "member not found")
		return
	}
	if uuidToString(target.UserID) == uuidToString(requester.UserID) {
		writeError(w, http.StatusBadRequest, "use forgot password on the sign-in page to reset your own password")
		return
	}

	// Taking over an account hands over every workspace it belongs to. Refuse
	// when the target is owner or admin anywhere the requester does not own,
	// so an admin can reset members and guests but not an admin or owner.
	var privileged int64
	if err := h.DB.QueryRow(r.Context(), `
		SELECT count(*) FROM member target
		WHERE target.user_id = $1
		  AND target.role IN ('owner', 'admin')
		  AND NOT EXISTS (
		    SELECT 1 FROM member actor
		    WHERE actor.workspace_id = target.workspace_id
		      AND actor.user_id = $2
		      AND actor.role = 'owner'
		  )`, target.UserID, requester.UserID).Scan(&privileged); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to reset password")
		return
	}
	if privileged > 0 {
		writeError(w, http.StatusForbidden, "this member is an owner or admin, and only the owner of that workspace can reset their password")
		return
	}

	rec, err := h.kunGetPasswordCredentialByUserID(r.Context(), h.DB, target.UserID)
	if err != nil {
		if isNotFound(err) {
			writeError(w, http.StatusBadRequest, "this member does not sign in with a password")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to reset password")
		return
	}

	temp, err := kunGenerateTempPassword()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to reset password")
		return
	}
	if err := h.kunApplyPasswordReset(r.Context(), rec.UserID, temp, nil, kunPasswordResetAudit{
		UserID:      rec.UserID,
		Method:      kunPasswordResetMethodAdmin,
		ActorUserID: requester.UserID,
		WorkspaceID: requester.WorkspaceID,
		ClientIP:    h.clientIPForRateLimit(r),
	}); err != nil {
		slog.Warn("member password reset failed", append(logger.RequestAttrs(r), "error", err, "user_id", uuidToString(rec.UserID), "workspace_id", workspaceID)...)
		writeError(w, http.StatusInternalServerError, "failed to reset password")
		return
	}
	slog.Info("member password reset by workspace manager", append(logger.RequestAttrs(r), "user_id", uuidToString(rec.UserID), "workspace_id", workspaceID)...)
	writeJSON(w, http.StatusOK, KunMemberPasswordResetResponse{
		UserID:            uuidToString(rec.UserID),
		Username:          rec.Username,
		TemporaryPassword: temp,
	})
}

// kunApplyPasswordReset writes the new hash and the audit row in one
// transaction; guard runs inside it so a consumed 2FA step and the password
// change land or roll back together.
func (h *Handler) kunApplyPasswordReset(ctx context.Context, userID pgtype.UUID, password string, guard func(dbExecutor) error, audit kunPasswordResetAudit) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	tx, err := h.TxStarter.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if guard != nil {
		if err := guard(tx); err != nil {
			return err
		}
	}
	tag, err := tx.Exec(ctx,
		`UPDATE user_password_credential SET password_hash = $2, updated_at = now() WHERE user_id = $1`,
		userID, string(hash))
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errors.New("password credential not found")
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO password_reset_audit (user_id, method, actor_user_id, workspace_id, client_ip) VALUES ($1, $2, $3, $4, $5)`,
		audit.UserID, audit.Method, audit.ActorUserID, audit.WorkspaceID, audit.ClientIP); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func kunGenerateTempPassword() (string, error) {
	max := big.NewInt(int64(len(kunTempPasswordAlphabet)))
	var b strings.Builder
	b.Grow(kunTempPasswordLen)
	for i := 0; i < kunTempPasswordLen; i++ {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b.WriteByte(kunTempPasswordAlphabet[n.Int64()])
	}
	return b.String(), nil
}
