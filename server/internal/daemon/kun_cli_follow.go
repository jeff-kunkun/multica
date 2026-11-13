package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"time"

	"github.com/multica-ai/multica/server/internal/daemon/processtree"
)

// Local operator policy: provider -> updater argv. The updater must target the
// discovered installation and select its latest stable release. No shell is added.
// Keeping installation policy local avoids guessing npm/native/managed installs.
type kunCLIFollowPolicy map[string][]string

func kunReadCLIFollowPolicy(path string) (kunCLIFollowPolicy, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read CLI follow policy: %w", err)
	}
	var policy kunCLIFollowPolicy
	if err := json.Unmarshal(raw, &policy); err != nil {
		return nil, fmt.Errorf("invalid CLI follow policy")
	}
	for provider, argv := range policy {
		if provider == "" || len(argv) == 0 || !filepath.IsAbs(argv[0]) {
			return nil, fmt.Errorf("CLI follow policy requires a provider and absolute updater path")
		}
	}
	return policy, nil
}

func (d *Daemon) kunCLIFollowLoop(ctx context.Context) {
	if os.Getenv("MULTICA_KUN_CLI_FOLLOW") != "1" {
		return
	}
	// Re-read every round so removing a provider stops following it without a
	// restart. Failed attempts back off for an hour; busy hosts retry next tick.
	next := map[string]time.Time{}
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for {
		d.kunCLIFollowRound(ctx, time.Now(), next)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (d *Daemon) kunCLIFollowRound(ctx context.Context, now time.Time, next map[string]time.Time) {
	if ctx.Err() != nil || os.Getenv("MULTICA_KUN_CLI_FOLLOW") != "1" {
		return
	}
	policy, err := kunReadCLIFollowPolicy(os.Getenv("MULTICA_KUN_CLI_FOLLOW_CONFIG"))
	if err != nil {
		d.logger.Warn("kun CLI follow: policy unavailable", "error", err)
		return
	}
	providers := make([]string, 0, len(policy))
	for provider := range policy {
		providers = append(providers, provider)
	}
	sort.Strings(providers)
	for _, provider := range providers {
		if now.Before(next[provider]) {
			continue
		}
		entry, installed := d.agents()[provider]
		if !installed || entry.Path == "" {
			continue
		}
		attempted, err := d.kunUpgradeCLI(ctx, policy[provider])
		if !attempted {
			continue
		}
		if err != nil {
			next[provider] = now.Add(time.Hour)
			d.logger.Warn("kun CLI follow: updater failed", "provider", provider, "error", err)
		} else {
			next[provider] = now.Add(24 * time.Hour)
			d.logger.Info("kun CLI follow: updater completed; official discovery will refresh the version", "provider", provider)
		}
		// Official version probing validates and publishes versions, including
		// partially failed upgrades. It remains the only registration mechanism.
		d.kickAgentDiscovery()
	}
}

func (d *Daemon) kunUpgradeCLI(ctx context.Context, argv []string) (bool, error) {
	if ctx.Err() != nil || !d.updating.CompareAndSwap(false, true) {
		return false, nil
	}
	defer d.updating.Store(false)
	// Reuse the official machine-wide barrier: no active task or in-flight
	// claim may overlap the update. This also serializes daemon self-updates.
	if !d.trySetClaimBarrier() {
		return false, nil
	}
	defer d.releaseClaimBarrier()
	if len(argv) == 0 || !filepath.IsAbs(argv[0]) {
		return true, fmt.Errorf("invalid updater command")
	}
	updateCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.Command(argv[0], argv[1:]...)
	// Never log updater output or argv: package managers may print credentials.
	if err := processtree.Run(updateCtx, cmd, 2*time.Second); err != nil {
		return true, fmt.Errorf("CLI updater did not complete successfully")
	}
	return true, nil
}
