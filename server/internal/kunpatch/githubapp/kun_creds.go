// Package githubapp supplies the optional database-backed deployment identity.
package githubapp

import (
	"crypto/sha256"
	"github.com/multica-ai/multica/server/internal/util/secretbox"
	"os"
	"strings"
	"sync"
)

type Credentials struct {
	AppID         string `json:"app_id"`
	Slug          string `json:"slug"`
	PrivateKey    string `json:"private_key"`
	WebhookSecret string `json:"webhook_secret"`
	ClientSecret  string `json:"client_secret"`
	ClientID      string `json:"client_id"`
}

var mu sync.RWMutex
var stored Credentials

func Enabled() bool       { return os.Getenv("MULTICA_KUN_GITHUB_CONNECTION") == "1" }
func Store(c Credentials) { mu.Lock(); stored = c; mu.Unlock() }

// Env preserves the official environment identity as a whole, including partial configuration.
func Env(name string) string {
	if !Enabled() {
		return strings.TrimSpace(os.Getenv(name))
	}
	for _, n := range []string{"GITHUB_APP_ID", "GITHUB_APP_SLUG", "GITHUB_APP_PRIVATE_KEY", "GITHUB_WEBHOOK_SECRET"} {
		if strings.TrimSpace(os.Getenv(n)) != "" {
			return strings.TrimSpace(os.Getenv(name))
		}
	}
	mu.RLock()
	defer mu.RUnlock()
	switch name {
	case "GITHUB_APP_ID":
		return stored.AppID
	case "GITHUB_APP_SLUG":
		return stored.Slug
	case "GITHUB_APP_PRIVATE_KEY":
		return stored.PrivateKey
	case "GITHUB_WEBHOOK_SECRET":
		return stored.WebhookSecret
	}
	return ""
}

// Box uses the same domain separation as the kun credential table.
func Box() (*secretbox.Box, error) {
	if raw := os.Getenv("MULTICA_GITHUB_APP_SECRET_KEY"); raw != "" {
		key, err := secretbox.LoadKey("MULTICA_GITHUB_APP_SECRET_KEY")
		if err != nil {
			return nil, err
		}
		return secretbox.New(key)
	}
	secret := strings.TrimSpace(os.Getenv("JWT_SECRET"))
	if secret == "" {
		return nil, secretbox.ErrInvalidKey
	}
	key := sha256.Sum256([]byte("multica/github-app-credential/v1:" + secret))
	return secretbox.New(key[:])
}
