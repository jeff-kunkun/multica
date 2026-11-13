package handler

// Patch 01-password-login: optional shared team TOTP code for password
// signup and self-service reset (MULTICA_SIGNUP_TOTP_SECRET, base32).
// Each accepted 30-second step is recorded in signup_totp_used_step so one
// code cannot be replayed, across restarts or replicas.

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	kunSignupTOTPSecretEnv = "MULTICA_SIGNUP_TOTP_SECRET"
	kunSignupTOTPDigits    = 6
	kunSignupTOTPPeriod    = int64(30)
	kunSignupTOTPWindow    = int64(1)
)

var (
	kunSignupTOTPMisconfig   sync.Once
	errKunSignupTOTPRejected = errors.New("invalid or expired team 2FA code")
)

// kunSignupTOTPSecret returns the decoded secret and whether the gate is on.
// A set but undecodable secret keeps the gate on and rejects every code.
func kunSignupTOTPSecret() (secret []byte, required bool) {
	raw := strings.TrimSpace(os.Getenv(kunSignupTOTPSecretEnv))
	if raw == "" {
		return nil, false
	}
	decoded, err := kunDecodeTOTPSecret(raw)
	if err != nil || len(decoded) == 0 {
		kunSignupTOTPMisconfig.Do(func() {
			slog.Warn("MULTICA_SIGNUP_TOTP_SECRET is set but is not valid base32; signup 2FA rejects all attempts")
		})
		return nil, true
	}
	return decoded, true
}

func kunDecodeTOTPSecret(raw string) ([]byte, error) {
	s := strings.ToUpper(strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' {
			return -1
		}
		return r
	}, strings.TrimSpace(raw)))
	s = strings.TrimRight(s, "=")
	return base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(s)
}

func kunTOTPCodeAt(secret []byte, unix int64) string {
	if unix < 0 {
		unix = 0
	}
	return kunHOTP(secret, uint64(unix/kunSignupTOTPPeriod), kunSignupTOTPDigits)
}

func kunHOTP(secret []byte, counter uint64, digits int) string {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], counter)
	mac := hmac.New(sha1.New, secret)
	_, _ = mac.Write(buf[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	bin := int(sum[offset]&0x7f)<<24 |
		int(sum[offset+1])<<16 |
		int(sum[offset+2])<<8 |
		int(sum[offset+3])
	mod := 1
	for i := 0; i < digits; i++ {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", digits, bin%mod)
}

// kunVerifySignupTOTP accepts the current step and one step either side and
// returns the matched step (closest to now).
func kunVerifySignupTOTP(secret []byte, code string, now time.Time) (step int64, ok bool) {
	if len(secret) == 0 {
		return 0, false
	}
	code = strings.TrimSpace(code)
	if len(code) != kunSignupTOTPDigits {
		return 0, false
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	current := now.Unix() / kunSignupTOTPPeriod
	var matched int64
	found := false
	for delta := -kunSignupTOTPWindow; delta <= kunSignupTOTPWindow; delta++ {
		candidate := current + delta
		if candidate < 0 {
			continue
		}
		expected := kunHOTP(secret, uint64(candidate), kunSignupTOTPDigits)
		if subtle.ConstantTimeCompare([]byte(expected), []byte(code)) == 1 {
			if !found || kunAbs64(delta) < kunAbs64(matched-current) {
				matched = candidate
				found = true
			}
		}
	}
	return matched, found
}

func kunSignupTOTPFingerprint(secret []byte) []byte {
	sum := sha256.Sum256(secret)
	return sum[:]
}

// kunConsumeSignupTOTP records the matched step inside the caller's
// transaction; the primary key (fingerprint, step) rejects a replay.
func kunConsumeSignupTOTP(ctx context.Context, q dbExecutor, secret []byte, code string, now time.Time) error {
	step, ok := kunVerifySignupTOTP(secret, code, now)
	if !ok {
		return errKunSignupTOTPRejected
	}
	_, err := q.Exec(ctx,
		`INSERT INTO signup_totp_used_step (secret_fingerprint, step) VALUES ($1, $2)`,
		kunSignupTOTPFingerprint(secret), step)
	if err != nil {
		if isUniqueViolation(err) {
			return errKunSignupTOTPRejected
		}
		return err
	}
	return nil
}

func kunAbs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
