package handler

// Tests for patch 01-password-login. Ported from the kun fork's
// auth_password_test.go, auth_password_reset_test.go and
// auth_signup_totp_test.go; names carry the TestKun prefix the replay
// script runs.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/multica-ai/multica/server/internal/testutil"
	"golang.org/x/crypto/bcrypt"
)

// RFC 6238 Appendix B SHA-1 secret, as base32 (the encoding TOTP apps use).
const kunRFC6238SecretBase32 = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"

func kunSetPasswordAuthEnv(t *testing.T, username, password, email string) {
	t.Helper()
	t.Setenv(kunPasswordAuthEnabledEnv, "true")
	t.Setenv(kunPasswordAuthUsernameEnv, username)
	t.Setenv(kunPasswordAuthPasswordEnv, password)
	t.Setenv(kunPasswordAuthEmailEnv, email)
}

func kunEnableBootstrap(t *testing.T) {
	t.Helper()
	kunSetPasswordAuthEnv(t, "kun", "s3cret-bootstrap", "password-auth-bootstrap@multica.ai")
}

func kunPostJSON(path string, body any, fn http.HandlerFunc) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	_ = json.NewEncoder(&buf).Encode(body)
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	fn(w, req)
	return w
}

func kunPostLogin(username, password string) *httptest.ResponseRecorder {
	return kunPostJSON("/auth/login", map[string]string{"username": username, "password": password}, testHandler.KunPasswordLogin)
}

func kunPostSignup(body map[string]string) *httptest.ResponseRecorder {
	return kunPostJSON("/auth/signup", body, testHandler.KunPasswordSignup)
}

func kunPostReset(username, totp, newPassword string) *httptest.ResponseRecorder {
	return kunPostJSON("/auth/reset-password", KunPasswordResetRequest{Username: username, Totp: totp, NewPassword: newPassword}, testHandler.KunPasswordReset)
}

func kunErrorMessage(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var got map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode error body: %v (%s)", err, w.Body.String())
	}
	return got["error"]
}

func kunCleanupUserByEmail(t *testing.T, email string) {
	t.Helper()
	ctx := context.Background()
	t.Cleanup(func() {
		if user, err := testHandler.Queries.GetUserByEmail(ctx, email); err == nil {
			if workspaces, listErr := testHandler.Queries.ListWorkspaces(ctx, user.ID); listErr == nil {
				for _, ws := range workspaces {
					_ = testHandler.Queries.DeleteWorkspace(ctx, ws.ID)
				}
			}
		}
		testPool.Exec(ctx, `DELETE FROM "user" WHERE email = $1`, email)
	})
}

func kunAssertUserAbsent(t *testing.T, email string) {
	t.Helper()
	_, err := testHandler.Queries.GetUserByEmail(context.Background(), email)
	if err == nil {
		t.Fatalf("user %q must not have been created", email)
	}
	if !isNotFound(err) {
		t.Fatalf("lookup %q: %v", email, err)
	}
}

func kunRFCSecret(t *testing.T) []byte {
	t.Helper()
	secret, err := kunDecodeTOTPSecret(kunRFC6238SecretBase32)
	if err != nil {
		t.Fatalf("decode RFC 6238 secret: %v", err)
	}
	return secret
}

func kunCleanupTOTPSteps(t *testing.T, secret []byte) {
	t.Helper()
	ctx := context.Background()
	fp := kunSignupTOTPFingerprint(secret)
	if _, err := testPool.Exec(ctx, `DELETE FROM signup_totp_used_step WHERE secret_fingerprint = $1`, fp); err != nil {
		t.Fatalf("clear signup_totp_used_step: %v", err)
	}
	t.Cleanup(func() {
		_, _ = testPool.Exec(ctx, `DELETE FROM signup_totp_used_step WHERE secret_fingerprint = $1`, fp)
	})
}

func kunEnableTOTP(t *testing.T) []byte {
	t.Helper()
	t.Setenv(kunSignupTOTPSecretEnv, kunRFC6238SecretBase32)
	secret := kunRFCSecret(t)
	kunCleanupTOTPSteps(t, secret)
	return secret
}

// kunPasswordUser inserts a user with a bcrypt credential, the way the kun
// fork stored them, and returns the user id and lowercase username.
func kunPasswordUser(t *testing.T, password string) (string, string) {
	t.Helper()
	username := "reset" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	userID := dbfx.User(t, username, username+"@signup.invalid")
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if _, err := testPool.Exec(t.Context(),
		`INSERT INTO user_password_credential (user_id, username, password_hash) VALUES ($1, $2, $3)`,
		parseUUID(userID), username, string(hash)); err != nil {
		t.Fatalf("insert credential: %v", err)
	}
	return userID, username
}

func kunHasAuthCookie(w *httptest.ResponseRecorder) bool {
	for _, c := range w.Result().Cookies() {
		if c.Name == "multica_auth" && c.Value != "" {
			return true
		}
	}
	return false
}

// --- switch and config ---

func TestKunPasswordAuthConfiguredRequiresAllFields(t *testing.T) {
	t.Setenv(kunPasswordAuthEnabledEnv, "")
	t.Setenv(kunPasswordAuthUsernameEnv, "")
	t.Setenv(kunPasswordAuthPasswordEnv, "")
	t.Setenv(kunPasswordAuthEmailEnv, "")
	if _, ok := kunPasswordAuthConfigured(); ok {
		t.Fatal("password auth must stay off by default")
	}
	t.Setenv(kunPasswordAuthEnabledEnv, "true")
	t.Setenv(kunPasswordAuthUsernameEnv, "kun")
	t.Setenv(kunPasswordAuthEmailEnv, "kun@example.com")
	if _, ok := kunPasswordAuthConfigured(); ok {
		t.Fatal("password auth must stay off when the password is missing")
	}
	kunSetPasswordAuthEnv(t, "kun", "s3cret", "kun@example.com")
	creds, ok := kunPasswordAuthConfigured()
	if !ok || creds.username != "kun" || creds.email != "kun@example.com" {
		t.Fatalf("expected on with creds, got ok=%v %+v", ok, creds)
	}
}

func TestKunPasswordRoutesRegistered(t *testing.T) {
	scopes := KunRegisteredScopes()
	if scopes[KunScopePublic] < 1 || scopes[KunScopeWorkspaceAdminByURL] < 1 {
		t.Fatalf("patch 01 routes not registered: %+v", scopes)
	}
}

func TestKunPasswordAuthConfigEndpoint(t *testing.T) {
	get := func() KunPasswordAuthConfigResponse {
		w := httptest.NewRecorder()
		testHandler.KunPasswordAuthConfig(w, httptest.NewRequest(http.MethodGet, "/auth/password-config", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("config: expected 200, got %d", w.Code)
		}
		var resp KunPasswordAuthConfigResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return resp
	}
	t.Setenv(kunPasswordAuthEnabledEnv, "")
	t.Setenv(kunSignupTOTPSecretEnv, kunRFC6238SecretBase32)
	if got := get(); got.PasswordAuth || got.SignupTotpRequired || got.PasswordReset {
		t.Fatalf("switch off must report all false, got %+v", got)
	}
	kunEnableBootstrap(t)
	t.Setenv(kunSignupTOTPSecretEnv, "")
	if got := get(); !got.PasswordAuth || got.SignupTotpRequired || got.PasswordReset {
		t.Fatalf("password only: got %+v", got)
	}
	t.Setenv(kunSignupTOTPSecretEnv, kunRFC6238SecretBase32)
	if got := get(); !got.PasswordAuth || !got.SignupTotpRequired || !got.PasswordReset {
		t.Fatalf("password + 2FA: got %+v", got)
	}
}

// --- login ---

func TestKunPasswordLoginDisabled(t *testing.T) {
	t.Setenv(kunPasswordAuthEnabledEnv, "")
	if w := kunPostLogin("kun", "s3cret"); w.Code != http.StatusNotFound {
		t.Fatalf("disabled: expected 404, got %d: %s", w.Code, w.Body.String())
	}
	if w := kunPostSignup(map[string]string{"username": "newbie", "password": "correct-horse"}); w.Code != http.StatusNotFound {
		t.Fatalf("signup disabled: expected 404, got %d", w.Code)
	}
}

func TestKunEmailCodeUntouchedWhenOff(t *testing.T) {
	t.Setenv(kunPasswordAuthEnabledEnv, "")
	w := kunPostJSON("/auth/send-code", map[string]string{"email": "not-an-email"}, testHandler.SendCode)
	if w.Code == http.StatusForbidden {
		t.Fatalf("switch off: send-code must behave like official, got 403 %s", w.Body.String())
	}
}

func TestKunEmailCodeRejectedWhenPasswordAuthOn(t *testing.T) {
	kunEnableBootstrap(t)
	w := kunPostJSON("/auth/send-code", map[string]string{"email": "password-send-blocked@multica.ai"}, testHandler.SendCode)
	if w.Code != http.StatusForbidden {
		t.Fatalf("send-code: expected 403, got %d: %s", w.Code, w.Body.String())
	}
	w = kunPostJSON("/auth/verify-code", map[string]string{"email": "password-send-blocked@multica.ai", "code": "123456"}, testHandler.VerifyCode)
	if w.Code != http.StatusForbidden {
		t.Fatalf("verify-code: expected 403, got %d: %s", w.Code, w.Body.String())
	}
}

func TestKunPasswordLoginWrongPassword(t *testing.T) {
	kunSetPasswordAuthEnv(t, "kun", "correct-horse", "password-wrong-test@multica.ai")
	if w := kunPostLogin("kun", "wrong-password"); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password: expected 401, got %d", w.Code)
	}
	if w := kunPostLogin("other-"+uuid.NewString()[:8], "correct-horse"); w.Code != http.StatusUnauthorized {
		t.Fatalf("unknown username: expected 401, got %d", w.Code)
	}
	if w := kunPostLogin("", ""); w.Code != http.StatusBadRequest {
		t.Fatalf("empty: expected 400, got %d", w.Code)
	}
}

func TestKunPasswordLoginBootstrapIssuesJWT(t *testing.T) {
	const email = "password-login-test@multica.ai"
	kunSetPasswordAuthEnv(t, "kun", "correct-horse-battery", email)
	kunCleanupUserByEmail(t, email)

	w := kunPostLogin("kun", "correct-horse-battery")
	if w.Code != http.StatusOK {
		t.Fatalf("login: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp LoginResponse
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Token == "" || resp.User.Email != email {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if !kunHasAuthCookie(w) {
		t.Fatal("expected multica_auth cookie")
	}
	if w := kunPostLogin("kun", "correct-horse-battery"); w.Code != http.StatusOK {
		t.Fatalf("existing user login: expected 200, got %d", w.Code)
	}
}

// An account created by the kun fork: a bcrypt hash at DefaultCost in
// user_password_credential with a mixed-case username lookup.
func TestKunLegacyForkPasswordAccountLogsIn(t *testing.T) {
	kunEnableBootstrap(t)
	username := "Legacy" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	email := strings.ToLower(username) + "@example.com"
	userID := dbfx.User(t, username, email)
	hash, err := bcrypt.GenerateFromPassword([]byte("old-fork-password"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if _, err := testPool.Exec(t.Context(),
		`INSERT INTO user_password_credential (user_id, username, password_hash) VALUES ($1, $2, $3)`,
		parseUUID(userID), strings.ToLower(username), string(hash)); err != nil {
		t.Fatalf("insert credential: %v", err)
	}
	w := kunPostLogin(username, "old-fork-password")
	if w.Code != http.StatusOK {
		t.Fatalf("legacy login: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp LoginResponse
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.User.ID != userID {
		t.Fatalf("legacy login returned user %q, want %q", resp.User.ID, userID)
	}
	if w := kunPostLogin(username, "wrong"); w.Code != http.StatusUnauthorized {
		t.Fatalf("legacy wrong password: expected 401, got %d", w.Code)
	}
}

// --- signup ---

func TestKunPasswordSignupRejectedWhenSignupDisabled(t *testing.T) {
	kunEnableBootstrap(t)
	t.Setenv(kunSignupTOTPSecretEnv, "")
	prev := testHandler.cfg
	testHandler.cfg = Config{AllowSignup: false}
	t.Cleanup(func() { testHandler.cfg = prev })
	w := kunPostSignup(map[string]string{"username": "newbie", "password": "correct-horse", "email": "signup-prohibited@multica.ai"})
	if w.Code != http.StatusForbidden {
		t.Fatalf("allow_signup=false: expected 403, got %d: %s", w.Code, w.Body.String())
	}
}

func TestKunPasswordSignupValidation(t *testing.T) {
	kunEnableBootstrap(t)
	t.Setenv(kunSignupTOTPSecretEnv, "")
	cases := []map[string]string{
		{"username": "a", "password": "correct-horse", "email": "signup-bad-user@multica.ai"},
		{"username": "newbie", "password": "short", "email": "signup-bad-pass@multica.ai"},
		{"username": "newbie", "password": "correct-horse", "email": "not-an-email"},
		{"username": "newbie", "password": "correct-horse", "email": "Bob@Signup.Invalid"},
	}
	for _, c := range cases {
		if w := kunPostSignup(c); w.Code != http.StatusBadRequest {
			t.Fatalf("%v: expected 400, got %d: %s", c, w.Code, w.Body.String())
		}
	}
}

func TestKunPasswordSignupSuccessAndLogin(t *testing.T) {
	const (
		email    = "password-signup-test@multica.ai"
		username = "signupdemo"
		password = "correct-horse-battery"
	)
	kunEnableBootstrap(t)
	t.Setenv(kunSignupTOTPSecretEnv, "")
	kunCleanupUserByEmail(t, email)

	w := kunPostSignup(map[string]string{"username": username, "password": password, "email": email})
	if w.Code != http.StatusOK {
		t.Fatalf("signup: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp LoginResponse
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Token == "" || resp.User.Email != email || resp.User.Name != username || !kunHasAuthCookie(w) {
		t.Fatalf("unexpected signup response: %+v", resp)
	}
	if w := kunPostLogin(strings.ToUpper(username), password); w.Code != http.StatusOK {
		t.Fatalf("login after signup: expected 200, got %d", w.Code)
	}
	if w := kunPostLogin(username, "wrong-password"); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password: expected 401, got %d", w.Code)
	}
	if w := kunPostSignup(map[string]string{"username": username, "password": password, "email": "password-signup-dup@multica.ai"}); w.Code != http.StatusConflict {
		t.Fatalf("duplicate username: expected 409, got %d", w.Code)
	}
	if w := kunPostSignup(map[string]string{"username": "otherdemo", "password": password, "email": email}); w.Code != http.StatusConflict {
		t.Fatalf("duplicate email: expected 409, got %d", w.Code)
	}
	if w := kunPostSignup(map[string]string{"username": "kun", "password": password, "email": "password-signup-env-user@multica.ai"}); w.Code != http.StatusConflict {
		t.Fatalf("env username: expected 409, got %d", w.Code)
	}
}

func TestKunResolveSignupEmail(t *testing.T) {
	if got, ok := kunNormalizeSignupEmail("  New.User@Example.COM "); !ok || got != "new.user@example.com" {
		t.Fatalf("normalize: got %q ok=%v", got, ok)
	}
	for _, bad := range []string{"nodot@localhost", "Name <new.user@example.com>", ""} {
		if _, ok := kunNormalizeSignupEmail(bad); ok {
			t.Fatalf("%q must be rejected", bad)
		}
	}
	if got, placeholder, ok := kunResolveSignupEmail("  ", "alice"); !ok || !placeholder || got != "alice@signup.invalid" {
		t.Fatalf("blank email: got %q placeholder=%v ok=%v", got, placeholder, ok)
	}
	if got, placeholder, ok := kunResolveSignupEmail("Alice@Example.COM", "alice"); !ok || placeholder || got != "alice@example.com" {
		t.Fatalf("real email: got %q placeholder=%v ok=%v", got, placeholder, ok)
	}
	if _, _, ok := kunResolveSignupEmail("abc", "alice"); ok {
		t.Fatal("invalid email must be rejected")
	}
}

func TestKunPasswordSignupOptionalEmail(t *testing.T) {
	kunEnableBootstrap(t)
	t.Setenv(kunSignupTOTPSecretEnv, "")
	const username = "noemaildup"
	placeholder := username + "@" + kunSignupPlaceholderEmailDomain
	kunCleanupUserByEmail(t, placeholder)

	w := kunPostSignup(map[string]string{"username": username, "password": "correct-horse-battery"})
	if w.Code != http.StatusOK {
		t.Fatalf("no email: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp LoginResponse
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.User.Email != placeholder {
		t.Fatalf("expected placeholder %q, got %q", placeholder, resp.User.Email)
	}
	w = kunPostSignup(map[string]string{"username": username, "password": "correct-horse-battery", "email": ""})
	if w.Code != http.StatusConflict || kunErrorMessage(t, w) != "username already taken" {
		t.Fatalf("duplicate: expected 409 username already taken, got %d %s", w.Code, w.Body.String())
	}
}

// --- team TOTP for signup ---

func TestKunTOTPRFC6238Vector(t *testing.T) {
	secret := kunRFCSecret(t)
	if got := kunTOTPCodeAt(secret, 59); got != "287082" {
		t.Fatalf("TOTP at unix 59: got %q, want 287082", got)
	}
	if _, ok := kunVerifySignupTOTP(secret, "287082", time.Unix(59, 0)); !ok {
		t.Fatal("RFC vector should verify")
	}
	if _, ok := kunVerifySignupTOTP(secret, "000000", time.Unix(59, 0)); ok {
		t.Fatal("wrong code must not verify")
	}
	if _, ok := kunVerifySignupTOTP(secret, "28708a", time.Unix(59, 0)); ok {
		t.Fatal("non-digit code must not verify")
	}
}

func TestKunSignupTOTPGate(t *testing.T) {
	kunEnableBootstrap(t)
	secret := kunEnableTOTP(t)

	const missing = "signup-totp-missing@multica.ai"
	kunCleanupUserByEmail(t, missing)
	if w := kunPostSignup(map[string]string{"username": "totpmiss", "password": "correct-horse", "email": missing}); w.Code != http.StatusUnauthorized {
		t.Fatalf("missing TOTP: expected 401, got %d", w.Code)
	}
	kunAssertUserAbsent(t, missing)

	const invalid = "signup-totp-invalid@multica.ai"
	kunCleanupUserByEmail(t, invalid)
	bad := "000000"
	if bad == kunTOTPCodeAt(secret, time.Now().Unix()) {
		bad = "111111"
	}
	if w := kunPostSignup(map[string]string{"username": "totpbad", "password": "correct-horse", "email": invalid, "totp": bad}); w.Code != http.StatusUnauthorized {
		t.Fatalf("invalid TOTP: expected 401, got %d", w.Code)
	}
	kunAssertUserAbsent(t, invalid)
}

func TestKunSignupTOTPSuccessAndReplay(t *testing.T) {
	kunEnableBootstrap(t)
	secret := kunEnableTOTP(t)
	const (
		email1 = "signup-totp-replay1@multica.ai"
		email2 = "signup-totp-replay2@multica.ai"
	)
	kunCleanupUserByEmail(t, email1)
	kunCleanupUserByEmail(t, email2)

	now := time.Now()
	code := kunTOTPCodeAt(secret, now.Unix())
	step, ok := kunVerifySignupTOTP(secret, code, now)
	if !ok {
		t.Fatal("current code must verify")
	}
	if w := kunPostSignup(map[string]string{"username": "totprep1", "password": "correct-horse-battery", "email": email1, "totp": code}); w.Code != http.StatusOK {
		t.Fatalf("first use: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if n := dbfx.Count(t, `SELECT count(*) FROM signup_totp_used_step WHERE secret_fingerprint = $1 AND step = $2`,
		kunSignupTOTPFingerprint(secret), step); n != 1 {
		t.Fatalf("consumed step rows: got %d, want 1", n)
	}
	if w := kunPostSignup(map[string]string{"username": "totprep2", "password": "correct-horse-battery", "email": email2, "totp": code}); w.Code != http.StatusUnauthorized {
		t.Fatalf("replay: expected 401, got %d", w.Code)
	}
	kunAssertUserAbsent(t, email2)
}

func TestKunSignupTOTPReplayFromSharedStore(t *testing.T) {
	kunEnableBootstrap(t)
	secret := kunEnableTOTP(t)
	const email = "signup-totp-shared@multica.ai"
	kunCleanupUserByEmail(t, email)

	now := time.Now()
	code := kunTOTPCodeAt(secret, now.Unix())
	step, _ := kunVerifySignupTOTP(secret, code, now)
	// Another replica already consumed this step.
	if _, err := testPool.Exec(t.Context(), `INSERT INTO signup_totp_used_step (secret_fingerprint, step) VALUES ($1, $2)`,
		kunSignupTOTPFingerprint(secret), step); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if w := kunPostSignup(map[string]string{"username": "totpshared", "password": "correct-horse-battery", "email": email, "totp": code}); w.Code != http.StatusUnauthorized {
		t.Fatalf("shared store replay: expected 401, got %d", w.Code)
	}
	kunAssertUserAbsent(t, email)
}

// --- password reset ---

func kunResetAuditCount(t *testing.T, userID, method string) int {
	t.Helper()
	return dbfx.Count(t, `SELECT count(*) FROM password_reset_audit WHERE user_id = $1 AND method = $2`, parseUUID(userID), method)
}

func TestKunPasswordResetSelfServiceFlow(t *testing.T) {
	kunEnableBootstrap(t)
	secret := kunEnableTOTP(t)
	userID, username := kunPasswordUser(t, "old-password-1")

	code := kunTOTPCodeAt(secret, time.Now().Unix())
	if w := kunPostReset(strings.ToUpper(username), code, "new-password-2"); w.Code != http.StatusNoContent {
		t.Fatalf("reset: expected 204, got %d: %s", w.Code, w.Body.String())
	}
	if w := kunPostLogin(username, "old-password-1"); w.Code != http.StatusUnauthorized {
		t.Fatalf("old password: expected 401, got %d", w.Code)
	}
	if w := kunPostLogin(username, "new-password-2"); w.Code != http.StatusOK {
		t.Fatalf("new password: expected 200, got %d", w.Code)
	}
	if n := kunResetAuditCount(t, userID, kunPasswordResetMethodSelf); n != 1 {
		t.Fatalf("self audit rows: got %d, want 1", n)
	}
	if w := kunPostReset(username, code, "third-password-3"); w.Code != http.StatusUnauthorized {
		t.Fatalf("replayed code: expected 401, got %d", w.Code)
	}
	if w := kunPostLogin(username, "new-password-2"); w.Code != http.StatusOK {
		t.Fatalf("replay must not change the password, got %d", w.Code)
	}
}

func TestKunPasswordResetRejectionsLookAlike(t *testing.T) {
	kunEnableBootstrap(t)
	secret := kunEnableTOTP(t)
	userID, username := kunPasswordUser(t, "old-password-1")
	good := kunTOTPCodeAt(secret, time.Now().Unix())
	bad := "000000"
	if bad == good {
		bad = "111111"
	}
	cases := map[string]*httptest.ResponseRecorder{
		"wrong code":       kunPostReset(username, bad, "new-password-2"),
		"unknown username": kunPostReset("nobody-"+uuid.NewString()[:8], good, "new-password-2"),
		"bootstrap user":   kunPostReset("kun", good, "new-password-2"),
	}
	for name, w := range cases {
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s: expected 401, got %d: %s", name, w.Code, w.Body.String())
		}
		if msg := kunErrorMessage(t, w); msg != kunPasswordResetRejectedMessage {
			t.Fatalf("%s: message %q leaks which part was wrong", name, msg)
		}
	}
	if w := kunPostLogin(username, "old-password-1"); w.Code != http.StatusOK {
		t.Fatalf("rejected resets must not change the password, got %d", w.Code)
	}
	if n := kunResetAuditCount(t, userID, kunPasswordResetMethodSelf); n != 0 {
		t.Fatalf("rejected resets wrote %d audit rows", n)
	}
	if w := kunPostReset(username, good, "short"); w.Code != http.StatusBadRequest {
		t.Fatalf("short password: expected 400, got %d", w.Code)
	}
}

func TestKunPasswordResetDisabledWithoutTeam2FA(t *testing.T) {
	kunEnableBootstrap(t)
	t.Setenv(kunSignupTOTPSecretEnv, "")
	if w := kunPostReset("anyone", "123456", "new-password-2"); w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 without team 2FA, got %d", w.Code)
	}
}

func kunResetMemberAs(t *testing.T, actorID, memberID string, mutate ...func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	req := newRequest("POST", "/api/workspaces/"+testWorkspaceID+"/members/"+memberID+"/reset-password", nil)
	req.Header.Set("X-User-ID", actorID)
	for _, m := range mutate {
		m(req)
	}
	req = testutil.WithURLParams(req, "id", testWorkspaceID, "memberId", memberID)
	w := httptest.NewRecorder()
	testHandler.KunResetMemberPassword(w, req)
	return w
}

func TestKunResetMemberPasswordByOwnerAndAdmin(t *testing.T) {
	kunEnableBootstrap(t)
	for _, actor := range []string{"owner", "admin"} {
		t.Run(actor, func(t *testing.T) {
			actorID := testUserID
			if actor == "admin" {
				actorID = dbfx.User(t, "Reset Admin", "reset-admin-"+uuid.NewString()+"@multica.ai")
				dbfx.Member(t, testWorkspaceID, actorID, "admin")
			}
			userID, username := kunPasswordUser(t, "old-password-1")
			memberID := dbfx.Member(t, testWorkspaceID, userID, "member")
			w := kunResetMemberAs(t, actorID, memberID)
			if w.Code != http.StatusOK {
				t.Fatalf("reset: expected 200, got %d: %s", w.Code, w.Body.String())
			}
			var resp KunMemberPasswordResetResponse
			if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if resp.Username != username || len(resp.TemporaryPassword) != kunTempPasswordLen {
				t.Fatalf("unexpected response: %+v", resp)
			}
			if w := kunPostLogin(username, resp.TemporaryPassword); w.Code != http.StatusOK {
				t.Fatalf("temporary password login: expected 200, got %d", w.Code)
			}
			if w := kunPostLogin(username, "old-password-1"); w.Code != http.StatusUnauthorized {
				t.Fatalf("old password: expected 401, got %d", w.Code)
			}
			if n := dbfx.Count(t,
				`SELECT count(*) FROM password_reset_audit WHERE user_id = $1 AND method = 'admin' AND actor_user_id = $2 AND workspace_id = $3`,
				parseUUID(userID), parseUUID(actorID), parseUUID(testWorkspaceID)); n != 1 {
				t.Fatalf("admin audit rows: got %d, want 1", n)
			}
		})
	}
}

func TestKunResetMemberPasswordRefusals(t *testing.T) {
	kunEnableBootstrap(t)

	t.Run("plain member", func(t *testing.T) {
		actorID := dbfx.User(t, "Reset Member", "reset-member-"+uuid.NewString()+"@multica.ai")
		dbfx.Member(t, testWorkspaceID, actorID, "member")
		userID, _ := kunPasswordUser(t, "old-password-1")
		memberID := dbfx.Member(t, testWorkspaceID, userID, "member")
		if w := kunResetMemberAs(t, actorID, memberID); w.Code != http.StatusForbidden {
			t.Fatalf("member: expected 403, got %d", w.Code)
		}
	})

	t.Run("admin cannot reset an admin or the owner", func(t *testing.T) {
		adminID := dbfx.User(t, "Reset Admin", "reset-admin-"+uuid.NewString()+"@multica.ai")
		dbfx.Member(t, testWorkspaceID, adminID, "admin")
		peerID, _ := kunPasswordUser(t, "old-password-1")
		peerMemberID := dbfx.Member(t, testWorkspaceID, peerID, "admin")
		if w := kunResetMemberAs(t, adminID, peerMemberID); w.Code != http.StatusForbidden {
			t.Fatalf("admin -> admin: expected 403, got %d", w.Code)
		}
		var ownerMemberID string
		dbfx.QueryRow(t, `SELECT id::text FROM member WHERE workspace_id = $1 AND user_id = $2`,
			parseUUID(testWorkspaceID), parseUUID(testUserID)).Scan(&ownerMemberID)
		if w := kunResetMemberAs(t, adminID, ownerMemberID); w.Code != http.StatusForbidden {
			t.Fatalf("admin -> owner: expected 403, got %d", w.Code)
		}
	})

	t.Run("agent task token", func(t *testing.T) {
		userID, _ := kunPasswordUser(t, "old-password-1")
		memberID := dbfx.Member(t, testWorkspaceID, userID, "member")
		w := kunResetMemberAs(t, testUserID, memberID, func(r *http.Request) { r.Header.Set("X-Actor-Source", "task_token") })
		if w.Code != http.StatusForbidden {
			t.Fatalf("task token: expected 403, got %d", w.Code)
		}
	})

	t.Run("target is admin of a workspace the owner does not own", func(t *testing.T) {
		userID, _ := kunPasswordUser(t, "old-password-1")
		memberID := dbfx.Member(t, testWorkspaceID, userID, "member")
		otherWS := dbfx.Workspace(t, "Other", "reset-other-"+uuid.NewString()[:8])
		dbfx.Member(t, otherWS, userID, "admin")
		if w := kunResetMemberAs(t, testUserID, memberID); w.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", w.Code)
		}
	})

	t.Run("no password credential", func(t *testing.T) {
		userID := dbfx.User(t, "Email Only", "email-only-"+uuid.NewString()+"@multica.ai")
		memberID := dbfx.Member(t, testWorkspaceID, userID, "member")
		if w := kunResetMemberAs(t, testUserID, memberID); w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", w.Code)
		}
	})

	t.Run("self", func(t *testing.T) {
		var ownerMemberID string
		dbfx.QueryRow(t, `SELECT id::text FROM member WHERE workspace_id = $1 AND user_id = $2`,
			parseUUID(testWorkspaceID), parseUUID(testUserID)).Scan(&ownerMemberID)
		if w := kunResetMemberAs(t, testUserID, ownerMemberID); w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", w.Code)
		}
	})

	t.Run("switch off", func(t *testing.T) {
		t.Setenv(kunPasswordAuthEnabledEnv, "")
		userID, _ := kunPasswordUser(t, "old-password-1")
		memberID := dbfx.Member(t, testWorkspaceID, userID, "member")
		if w := kunResetMemberAs(t, testUserID, memberID); w.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d", w.Code)
		}
	})
}
