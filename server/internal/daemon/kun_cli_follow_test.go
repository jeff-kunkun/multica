package daemon

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func kunUpdater(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake updater")
	}
	path := filepath.Join(t.TempDir(), "updater")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestKunCLIFollowPolicyAndDefault(t *testing.T) {
	t.Setenv("MULTICA_KUN_CLI_FOLLOW", "")
	d := &Daemon{}
	d.kunCLIFollowRound(t.Context(), time.Now(), nil)
	path := filepath.Join(t.TempDir(), "follow.json")
	for _, body := range []string{`{`, `{"claude":[]}`, `{"claude":["relative"]}`, `{"claude":"wrong"}`} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := kunReadCLIFollowPolicy(path); err == nil {
			t.Fatalf("accepted %s", body)
		}
	}
	if err := os.WriteFile(path, []byte(`{"claude":["/test/claude","update"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if p, err := kunReadCLIFollowPolicy(path); err != nil || len(p["claude"]) != 2 {
		t.Fatalf("policy %v: %v", p, err)
	}
}

func TestKunCLIUpgradeDefersWhileBusy(t *testing.T) {
	script := kunUpdater(t, "exit 0")
	for _, state := range []string{"task", "claim", "barrier", "update"} {
		t.Run(state, func(t *testing.T) {
			d := &Daemon{}
			switch state {
			case "task":
				d.activeTasks.Store(1)
			case "claim":
				d.claimsInFlight = 1
			case "barrier":
				d.pauseClaims = true
			case "update":
				d.updating.Store(true)
			}
			if attempted, err := d.kunUpgradeCLI(t.Context(), []string{script}); attempted || err != nil {
				t.Fatalf("ran while %s: %v %v", state, attempted, err)
			}
		})
	}
}

func TestKunCLIUpgradeOwnsBarrierAndCancelsProcess(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "started")
	script := kunUpdater(t, `printf started > "$1"
exec sleep 30`)
	d := &Daemon{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() { _, err := d.kunUpgradeCLI(ctx, []string{script, marker}); result <- err }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("updater not started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if d.tryEnterClaim() {
		d.exitClaim()
		t.Fatal("claim entered during update")
	}
	if attempted, _ := d.kunUpgradeCLI(t.Context(), []string{script}); attempted {
		t.Fatal("concurrent update entered")
	}
	cancel()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("cancelled updater succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("updater did not stop")
	}
	if !d.tryEnterClaim() {
		t.Fatal("claim barrier leaked")
	}
	d.exitClaim()
	if d.updating.Load() {
		t.Fatal("update barrier leaked")
	}
}

func TestKunCLIFollowCooldownFailureAndDiscovery(t *testing.T) {
	t.Setenv("MULTICA_KUN_CLI_FOLLOW", "1")
	marker := filepath.Join(t.TempDir(), "runs")
	script := kunUpdater(t, `printf '%s\n' "$2" >> "$1"`)
	policyPath := filepath.Join(t.TempDir(), "follow.json")
	policy := kunCLIFollowPolicy{"claude": {script, marker, "$(no-shell)"}, "missing": {script, marker, "unexpected"}}
	writePolicy := func() {
		raw, _ := json.Marshal(policy)
		if err := os.WriteFile(policyPath, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	writePolicy()
	t.Setenv("MULTICA_KUN_CLI_FOLLOW_CONFIG", policyPath)
	d := &Daemon{cfg: Config{Agents: map[string]AgentEntry{"claude": {Path: script}}}, logger: slog.New(slog.NewTextHandler(io.Discard, nil)), agentDiscoveryKick: make(chan struct{}, 1)}
	now := time.Now()
	next := map[string]time.Time{}
	d.kunCLIFollowRound(t.Context(), now, next)
	d.kunCLIFollowRound(t.Context(), now.Add(time.Hour), next)
	raw, err := os.ReadFile(marker)
	if err != nil || string(raw) != "$(no-shell)\n" {
		t.Fatalf("bad update argv/cooldown %q: %v", raw, err)
	}
	if !next["claude"].Equal(now.Add(24*time.Hour)) || len(d.agentDiscoveryKick) != 1 {
		t.Fatal("missing daily cooldown/discovery")
	}
	<-d.agentDiscoveryKick
	policy["claude"] = []string{kunUpdater(t, "exit 1")}
	writePolicy()
	later := now.Add(25 * time.Hour)
	d.kunCLIFollowRound(t.Context(), later, next)
	if !next["claude"].Equal(later.Add(time.Hour)) || len(d.agentDiscoveryKick) != 1 {
		t.Fatal("failure did not back off and rediscover")
	}
	delete(policy, "claude")
	writePolicy()
	d.kunCLIFollowRound(t.Context(), later.Add(2*time.Hour), next)
	raw, _ = os.ReadFile(marker)
	if strings.Count(string(raw), "\n") != 1 {
		t.Fatal("removed or absent CLI updated")
	}
}
