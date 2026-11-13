package daemon

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/pkg/agent"
)

func kunTestAccounts(t *testing.T, home, provider string) {
	t.Helper()
	witness := ".credentials.json"
	if provider == "dsh" {
		witness = ".credentials.yaml"
	}
	for _, n := range []int{1, 2, 3} {
		dir := kunAccountHome(home, provider, n)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if n != 3 {
			if err := os.WriteFile(filepath.Join(dir, witness), []byte("synthetic-login"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestKunAccountBackendExecutionAndSwitch(t *testing.T) {
	t.Setenv("MULTICA_KUN_ACCOUNT_SWITCH", "1")
	for _, provider := range []string{"claude", "dsh"} {
		t.Run(provider, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			kunTestAccounts(t, home, provider)
			raw := json.RawMessage(`{"` + provider + `_slots":{"active_account":1,"accounts":[1,3,2],"auto_switch":true}}`)
			task := Task{Agent: &AgentData{RuntimeConfig: raw}}
			capture := filepath.Join(t.TempDir(), "captured")
			bin := filepath.Join(t.TempDir(), provider)
			script := "#!/bin/sh\nset -eu\nprintf '%s' \"$" + kunAccountEnvKey(provider) + "\" > \"$KUN_CAPTURE\"\n"
			if provider == "claude" {
				script += "IFS= read -r input\nprintf '%s\\n' '{\"type\":\"result\",\"subtype\":\"error\",\"is_error\":true,\"result\":\"quota exceeded\"}'\n"
			} else {
				script += "printf '%s\\n' '{\"v\":1,\"type\":\"ready\",\"runtime\":\"dsh\",\"protocol_version\":1}'\nIFS= read -r input\nprintf '%s\\n' '{\"v\":1,\"type\":\"result\",\"request_id\":\"kun-test\",\"status\":\"failed\",\"error\":{\"code\":\"quota_exceeded\",\"message\":\"quota exceeded\"}}'\n"
			}
			if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			d := &Daemon{logger: slog.Default()}
			for _, wantSlot := range []int{1, 2, 1} {
				env := map[string]string{"KUN_CAPTURE": capture, kunAccountEnvKey(provider): "/custom-env-must-not-win"}
				if err := d.kunPrepareTaskAccount(provider, task, env); err != nil {
					t.Fatal(err)
				}
				backend, err := agent.ResolveBackend(provider, agent.Config{ExecutablePath: bin, Env: env, Logger: slog.Default(), TaskID: "kun-test"})
				if err != nil {
					t.Fatal(err)
				}
				session, err := backend.Execute(context.Background(), "synthetic test", agent.ExecOptions{Cwd: t.TempDir(), Timeout: 5 * time.Second})
				if err != nil {
					t.Fatal(err)
				}
				for range session.Messages {
				}
				result := <-session.Result
				if result.Status != "failed" || !strings.Contains(result.Error, "quota") {
					t.Fatalf("unexpected result: %+v", result)
				}
				got, err := os.ReadFile(capture)
				if err != nil || string(got) != kunAccountHome(home, provider, wantSlot) {
					t.Fatalf("executed account %q, want slot %d: %v", got, wantSlot, err)
				}
				d.kunRecordTaskAccount(provider, env, result)
				if kunReadAccountState(home)[string(got)].At == 0 {
					t.Fatal("actual execution account was not recorded")
				}
			}
			rows := kunProbeAccounts(home)
			if len(rows) != 3 || rows[2].SignedIn {
				t.Fatalf("unexpected discovery: %+v", rows)
			}
			info, err := os.Stat(kunAccountStatePath(home))
			if err != nil || info.Mode().Perm() != 0600 {
				t.Fatalf("state permissions: %v %v", info, err)
			}
		})
	}
}

func TestKunAccountDoesNotBurnOnOutputOrCapacity(t *testing.T) {
	t.Setenv("MULTICA_KUN_ACCOUNT_SWITCH", "1")
	home := t.TempDir()
	for _, result := range []agent.Result{
		{Status: "completed", Output: "quota exceeded", Error: "quota exceeded"},
		{Status: "failed", Output: "quota exceeded", Error: "HTTP 429 too many requests"},
		{Status: "cancelled", Error: "quota exceeded"},
		{Status: "failed", Output: "quota exceeded", Error: "connection refused"},
	} {
		if err := kunRecordAccountQuota(home, "claude", nil, result, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if len(kunReadAccountState(home)) != 0 {
		t.Fatal("non-quota failure burned account")
	}
}

func TestKunAccountOptInAndManualOverride(t *testing.T) {
	home := t.TempDir()
	kunTestAccounts(t, home, "claude")
	raw := json.RawMessage(`{"claude_slots":{"active_account":2,"accounts":[1,2],"auto_switch":false}}`)
	env := map[string]string{"CLAUDE_CONFIG_DIR": "/manual"}
	t.Setenv("MULTICA_KUN_ACCOUNT_SWITCH", "")
	if err := kunApplyAccount("claude", raw, env, home); err != nil || env["CLAUDE_CONFIG_DIR"] != "/manual" {
		t.Fatalf("disabled changed env: %v", err)
	}
	t.Setenv("MULTICA_KUN_ACCOUNT_SWITCH", "1")
	if err := kunRecordAccountQuota(home, "claude", map[string]string{"CLAUDE_CONFIG_DIR": kunAccountHome(home, "claude", 2)}, agent.Result{Status: "failed", Error: "quota exceeded"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := kunApplyAccount("claude", raw, env, home); err != nil || env["CLAUDE_CONFIG_DIR"] != kunAccountHome(home, "claude", 2) {
		t.Fatalf("manual selection changed: %v", err)
	}
	raw = json.RawMessage(`{"claude_slots":{"active_account":2,"accounts":[1,2],"auto_switch":true}}`)
	if err := kunRecordAccountQuota(home, "claude", env, agent.Result{Status: "failed", Error: "quota exceeded"}, time.Now().Add(-10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := kunApplyAccount("claude", raw, env, home); err != nil || env["CLAUDE_CONFIG_DIR"] != kunAccountHome(home, "claude", 2) {
		t.Fatalf("expired mark still switched: %v", err)
	}
	for _, config := range []string{`{"claude_slots":{"active_account":33}}`, `{"claude_slots":{"active_account":4}}`, `{"claude_slots":{"active_account":"bad"}}`} {
		if err := kunApplyAccount("claude", json.RawMessage(config), env, home); err == nil {
			t.Fatal("invalid selection accepted")
		}
	}
}

func TestKunAccountHeartbeatReport(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	kunTestAccounts(t, home, "dsh")
	t.Setenv("MULTICA_KUN_ACCOUNT_SWITCH", "1")
	var calls atomic.Int32
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	defer close(release)
	d, _ := localSkillReportDaemon(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/api/daemon/runtimes/rt-kun/kun-accounts" {
			t.Errorf("path: %s", r.URL.Path)
		}
		var payload struct {
			Accounts []kunAccount `json:"accounts"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || len(payload.Accounts) != 3 {
			t.Errorf("report: %+v %v", payload, err)
		}
		started <- struct{}{}
		<-release
		w.Write([]byte(`{"ok":true}`))
	})
	returned := make(chan struct{})
	go func() { d.handleHeartbeatActions(context.Background(), "rt-kun", nil); close(returned) }()
	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatal("account report blocked heartbeat")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("no report")
	}
	d.handleHeartbeatActions(context.Background(), "rt-kun", nil)
	if calls.Load() != 1 {
		t.Fatal("duplicate report in flight")
	}
	t.Setenv("MULTICA_KUN_ACCOUNT_SWITCH", "")
	d.kunReportAccounts(context.Background(), "rt-kun")
	if calls.Load() != 1 {
		t.Fatal("disabled still reporting")
	}
}
