package handler

// Patch 01-password-login: self-host username + password sign-in.
//
// Off unless MULTICA_KUN_PASSWORD_AUTH=1 (or legacy MULTICA_PASSWORD_AUTH=1)
// together with the bootstrap account
// (MULTICA_PASSWORD_AUTH_USERNAME / _PASSWORD / _EMAIL). A half-set switch
// stays off so a typo cannot lock operators out of email login. While on,
// the official email-code endpoints answer 403 (see kunRejectEmailLogin);
// Google sign-in is untouched.
//
// Accounts created through signup live in user_password_credential (bcrypt
// hashes), the same table and hash format the earlier kun fork wrote, so
// existing accounts keep working after the upgrade.

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/multica-ai/multica/server/internal/analytics"
	"github.com/multica-ai/multica/server/internal/auth"
	"github.com/multica-ai/multica/server/internal/logger"
	obsmetrics "github.com/multica-ai/multica/server/internal/metrics"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"golang.org/x/crypto/bcrypt"
)

const (
	kunPasswordAuthEnabledEnv  = "MULTICA_PASSWORD_AUTH"
	kunPasswordAuthUsernameEnv = "MULTICA_PASSWORD_AUTH_USERNAME"
	kunPasswordAuthPasswordEnv = "MULTICA_PASSWORD_AUTH_PASSWORD"
	kunPasswordAuthEmailEnv    = "MULTICA_PASSWORD_AUTH_EMAIL"

	kunMaxLoginUsernameLen  = 256
	kunMaxLoginPasswordLen  = 1024
	kunMinSignupPasswordLen = 8
	kunMaxSignupEmailLen    = 254

	// RFC 2606 reserved TLD. Signup without an email gets a per-username
	// placeholder so user.email stays NOT NULL and unique.
	kunSignupPlaceholderEmailDomain = "signup.invalid"
)

var (
	errKunInvalidPasswordCreds = errors.New("invalid username or password")
	kunSignupUsernameRe        = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{1,31}$`)
	kunPasswordAuthMisconfig   sync.Once
)

func init() {
	KunRegisterRoutes(KunScopePublic, func(r chi.Router, h *Handler, d KunRouteDeps) {
		r.Get("/auth/password-config", h.KunPasswordAuthConfig)
		r.With(d.AuthRL).Post("/auth/login", h.KunPasswordLogin)
		r.With(d.AuthRL).Post("/auth/signup", h.KunPasswordSignup)
		r.With(d.AuthRL).Post("/auth/reset-password", h.KunPasswordReset)
	})
	KunRegisterRoutes(KunScopeWorkspaceAdminByURL, func(r chi.Router, h *Handler, _ KunRouteDeps) {
		r.Post("/members/{memberId}/reset-password", h.KunResetMemberPassword)
	})
}

type kunPasswordAuthCreds struct {
	username string
	password string
	email    string
}

func kunEnvTruthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func kunSecretEqual(a, b string) bool {
	ha := sha256.Sum256([]byte(a))
	hb := sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}

// kunPasswordAuthConfigured reports whether username + password sign-in is on.
func kunPasswordAuthConfigured() (kunPasswordAuthCreds, bool) {
	enabled, present := os.LookupEnv("MULTICA_KUN_PASSWORD_AUTH")
	if !present {
		enabled = os.Getenv(kunPasswordAuthEnabledEnv)
	}
	if !kunEnvTruthy(enabled) {
		return kunPasswordAuthCreds{}, false
	}
	username := strings.TrimSpace(os.Getenv(kunPasswordAuthUsernameEnv))
	password := strings.TrimSpace(os.Getenv(kunPasswordAuthPasswordEnv))
	email := strings.ToLower(strings.TrimSpace(os.Getenv(kunPasswordAuthEmailEnv)))
	if username == "" || password == "" || !strings.Contains(email, "@") {
		kunPasswordAuthMisconfig.Do(func() {
			slog.Warn("MULTICA_PASSWORD_AUTH is set but username, password, or email is incomplete; password login stays disabled")
		})
		return kunPasswordAuthCreds{}, false
	}
	return kunPasswordAuthCreds{username: username, password: password, email: email}, true
}

// kunRejectEmailLogin is the hook the official SendCode/VerifyCode call:
// with password sign-in on, email-code login is closed.
func kunRejectEmailLogin(w http.ResponseWriter) bool {
	if _, ok := kunPasswordAuthConfigured(); !ok {
		return false
	}
	writeError(w, http.StatusForbidden, "email verification login is disabled")
	return true
}

// KunPasswordAuthConfigResponse tells the sign-in page which form to show.
type KunPasswordAuthConfigResponse struct {
	PasswordAuth       bool `json:"password_auth"`
	SignupTotpRequired bool `json:"signup_totp_required"`
	PasswordReset      bool `json:"password_reset"`
}

// KunPasswordAuthConfig is public: the sign-in page reads it before login.
func (h *Handler) KunPasswordAuthConfig(w http.ResponseWriter, r *http.Request) {
	resp := KunPasswordAuthConfigResponse{}
	if _, ok := kunPasswordAuthConfigured(); ok {
		resp.PasswordAuth = true
		_, resp.SignupTotpRequired = kunSignupTOTPSecret()
		resp.PasswordReset = resp.SignupTotpRequired
	}
	writeJSON(w, http.StatusOK, resp)
}

type KunPasswordLoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type KunPasswordSignupRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Email    string `json:"email"`
	// Totp is the shared team 2FA code. Required only when
	// MULTICA_SIGNUP_TOTP_SECRET is set.
	Totp string `json:"totp,omitempty"`
}

func (h *Handler) KunPasswordLogin(w http.ResponseWriter, r *http.Request) {
	if _, ok := kunPasswordAuthConfigured(); !ok {
		writeError(w, http.StatusNotFound, "password login is not enabled")
		return
	}
	var req KunPasswordLoginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	username := strings.TrimSpace(req.Username)
	password := strings.TrimSpace(req.Password)
	if username == "" || password == "" || len(username) > kunMaxLoginUsernameLen || len(password) > kunMaxLoginPasswordLen {
		writeError(w, http.StatusBadRequest, "username and password are required")
		return
	}

	user, isNew, err := h.kunAuthenticatePasswordUser(r.Context(), username, password)
	if err != nil {
		var signupErr SignupError
		switch {
		case errors.Is(err, errKunInvalidPasswordCreds):
			writeError(w, http.StatusUnauthorized, "invalid username or password")
		case errors.Is(err, auth.ErrTemporarilyDisabledUser):
			writeError(w, http.StatusForbidden, auth.TemporarilyDisabledUserError)
		case errors.As(err, &signupErr):
			writeError(w, http.StatusForbidden, signupErr.Error())
		default:
			slog.Warn("password login failed", append(logger.RequestAttrs(r), "error", err)...)
			writeError(w, http.StatusInternalServerError, "failed to sign in")
		}
		return
	}
	h.kunWritePasswordAuthSuccess(w, r, user, isNew, "user logged in via password")
}

func (h *Handler) KunPasswordSignup(w http.ResponseWriter, r *http.Request) {
	if _, ok := kunPasswordAuthConfigured(); !ok {
		writeError(w, http.StatusNotFound, "password signup is not enabled")
		return
	}
	var req KunPasswordSignupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	username, ok := kunNormalizeSignupUsername(req.Username)
	if !ok {
		writeError(w, http.StatusBadRequest, "username must be 2-32 characters of letters, numbers, dots, underscores, or hyphens")
		return
	}
	email, placeholderEmail, ok := kunResolveSignupEmail(req.Email, username)
	if !ok {
		writeError(w, http.StatusBadRequest, "a valid email address is required")
		return
	}
	req.Password = strings.TrimSpace(req.Password) // Match the kun fork's signup/login normalization.
	if !kunValidNewPassword(req.Password) {
		writeError(w, http.StatusBadRequest, "password must be at least 8 characters and at most 72 bytes")
		return
	}

	totpSecret, totpRequired := kunSignupTOTPSecret()
	if totpRequired {
		if strings.TrimSpace(req.Totp) == "" {
			writeError(w, http.StatusUnauthorized, "team 2FA code is required")
			return
		}
		if _, ok := kunVerifySignupTOTP(totpSecret, req.Totp, time.Now()); !ok {
			writeError(w, http.StatusUnauthorized, "invalid or expired team 2FA code")
			return
		}
	}

	if creds, envOK := kunPasswordAuthConfigured(); envOK && strings.EqualFold(username, creds.username) {
		writeError(w, http.StatusConflict, "username already taken")
		return
	}
	// The official signup policy (ALLOW_SIGNUP, allowlists, invitations)
	// applies to password signup too.
	if err := h.checkSignupAllowed(r.Context(), email, true); err != nil {
		var signupErr SignupError
		if errors.As(err, &signupErr) {
			writeError(w, http.StatusForbidden, signupErr.Error())
			return
		}
		writeError(w, http.StatusForbidden, "user registration is disabled")
		return
	}
	if auth.IsTemporarilyDisabledUserEmail(email) {
		writeError(w, http.StatusForbidden, auth.TemporarilyDisabledUserError)
		return
	}

	conflict := func() {
		if placeholderEmail {
			// Placeholder addresses derive from the username.
			writeError(w, http.StatusConflict, "username already taken")
			return
		}
		writeError(w, http.StatusConflict, "email already registered")
	}
	if _, err := h.Queries.GetUserByEmail(r.Context(), email); err == nil {
		conflict()
		return
	} else if !isNotFound(err) {
		writeError(w, http.StatusInternalServerError, "failed to create user")
		return
	}
	if _, err := h.kunGetPasswordCredentialByUsername(r.Context(), h.DB, username); err == nil {
		writeError(w, http.StatusConflict, "username already taken")
		return
	} else if !isNotFound(err) {
		writeError(w, http.StatusInternalServerError, "failed to create user")
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create user")
		return
	}

	tx, err := h.TxStarter.Begin(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create user")
		return
	}
	defer tx.Rollback(r.Context())

	user, err := h.Queries.WithTx(tx).CreateUser(r.Context(), db.CreateUserParams{Name: username, Email: email})
	if err != nil {
		if isUniqueViolation(err) {
			conflict()
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to create user")
		return
	}
	if _, err := tx.Exec(r.Context(),
		`INSERT INTO user_password_credential (user_id, username, password_hash) VALUES ($1, $2, $3)`,
		user.ID, username, string(hash)); err != nil {
		if isUniqueViolation(err) {
			writeError(w, http.StatusConflict, "username already taken")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to create user")
		return
	}
	if totpRequired {
		if err := kunConsumeSignupTOTP(r.Context(), tx, totpSecret, req.Totp, time.Now()); err != nil {
			if errors.Is(err, errKunSignupTOTPRejected) {
				writeError(w, http.StatusUnauthorized, "invalid or expired team 2FA code")
				return
			}
			writeError(w, http.StatusInternalServerError, "failed to create user")
			return
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create user")
		return
	}

	h.kunWritePasswordAuthSuccess(w, r, user, true, "user signed up via password")
}

func (h *Handler) kunAuthenticatePasswordUser(ctx context.Context, username, password string) (db.User, bool, error) {
	if creds, ok := kunPasswordAuthConfigured(); ok && kunSecretEqual(username, creds.username) {
		if !kunSecretEqual(password, creds.password) {
			return db.User{}, false, errKunInvalidPasswordCreds
		}
		return h.findOrCreateUser(ctx, creds.email)
	}

	rec, err := h.kunGetPasswordCredentialByUsername(ctx, h.DB, username)
	if err != nil {
		if isNotFound(err) {
			return db.User{}, false, errKunInvalidPasswordCreds
		}
		return db.User{}, false, err
	}
	if bcrypt.CompareHashAndPassword([]byte(rec.PasswordHash), []byte(password)) != nil {
		return db.User{}, false, errKunInvalidPasswordCreds
	}
	user, err := h.Queries.GetUser(ctx, rec.UserID)
	if err != nil {
		if isNotFound(err) {
			return db.User{}, false, errKunInvalidPasswordCreds
		}
		return db.User{}, false, err
	}
	if auth.IsTemporarilyDisabledUser(uuidToString(user.ID), user.Email) {
		return db.User{}, false, auth.ErrTemporarilyDisabledUser
	}
	return user, false, nil
}

// kunWritePasswordAuthSuccess issues the session exactly like VerifyCode.
func (h *Handler) kunWritePasswordAuthSuccess(w http.ResponseWriter, r *http.Request, user db.User, isNew bool, action string) {
	if isNew {
		obsmetrics.RecordEvent(h.Analytics, h.Metrics, analytics.Signup(uuidToString(user.ID), user.Email, signupSourceFromRequest(r)))
	}
	tokenString, err := h.issueJWT(user)
	if err != nil {
		if errors.Is(err, auth.ErrTemporarilyDisabledUser) {
			writeError(w, http.StatusForbidden, auth.TemporarilyDisabledUserError)
			return
		}
		slog.Warn("password auth failed", append(logger.RequestAttrs(r), "error", err, "user_id", uuidToString(user.ID))...)
		writeError(w, http.StatusInternalServerError, "failed to generate token")
		return
	}
	if err := auth.SetAuthCookies(w, tokenString); err != nil {
		slog.Warn("failed to set auth cookies", "error", err)
	}
	if h.CFSigner != nil {
		for _, cookie := range h.CFSigner.SignedCookies(time.Now().Add(auth.AuthTokenTTL())) {
			http.SetCookie(w, cookie)
		}
	}
	slog.Info(action, append(logger.RequestAttrs(r), "user_id", uuidToString(user.ID))...)
	writeJSON(w, http.StatusOK, LoginResponse{Token: tokenString, User: h.userToResponse(user)})
}

func kunValidNewPassword(password string) bool {
	return utf8.RuneCountInString(password) >= kunMinSignupPasswordLen && len(password) <= 72
}

func kunNormalizeSignupUsername(raw string) (string, bool) {
	username := strings.TrimSpace(raw)
	if !kunSignupUsernameRe.MatchString(username) {
		return "", false
	}
	return strings.ToLower(username), true
}

func kunNormalizeSignupEmail(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > kunMaxSignupEmailLen {
		return "", false
	}
	addr, err := mail.ParseAddress(trimmed)
	if err != nil || !strings.EqualFold(addr.Address, trimmed) {
		return "", false
	}
	email := strings.ToLower(addr.Address)
	at := strings.LastIndex(email, "@")
	if at < 1 || at == len(email)-1 || !strings.Contains(email[at+1:], ".") {
		return "", false
	}
	return email, true
}

// kunResolveSignupEmail turns a blank email into the username placeholder;
// a given email must be valid and must not squat the placeholder domain.
func kunResolveSignupEmail(raw, username string) (email string, placeholder bool, ok bool) {
	if strings.TrimSpace(raw) == "" {
		return username + "@" + kunSignupPlaceholderEmailDomain, true, true
	}
	email, ok = kunNormalizeSignupEmail(raw)
	if ok && strings.HasSuffix(email, "@"+kunSignupPlaceholderEmailDomain) {
		return "", false, false
	}
	return email, false, ok
}

// --- user_password_credential access (raw SQL; the patch adds no sqlc code) ---

type kunPasswordCredential struct {
	UserID       pgtype.UUID
	Username     string
	PasswordHash string
}

func (h *Handler) kunGetPasswordCredentialByUsername(ctx context.Context, q dbExecutor, username string) (kunPasswordCredential, error) {
	var c kunPasswordCredential
	err := q.QueryRow(ctx,
		`SELECT user_id, username, password_hash FROM user_password_credential WHERE lower(username) = lower($1)`,
		username).Scan(&c.UserID, &c.Username, &c.PasswordHash)
	return c, err
}

func (h *Handler) kunGetPasswordCredentialByUserID(ctx context.Context, q dbExecutor, userID pgtype.UUID) (kunPasswordCredential, error) {
	var c kunPasswordCredential
	err := q.QueryRow(ctx,
		`SELECT user_id, username, password_hash FROM user_password_credential WHERE user_id = $1`,
		userID).Scan(&c.UserID, &c.Username, &c.PasswordHash)
	return c, err
}
