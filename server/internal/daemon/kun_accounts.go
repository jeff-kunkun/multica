package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/multica-ai/multica/server/pkg/agent"
	"github.com/multica-ai/multica/server/pkg/taskfailure"
)

type kunAccount struct {
	CLI          string `json:"cli"`
	Account      int    `json:"account"`
	Home         string `json:"home"`
	SignedIn     bool   `json:"signed_in"`
	QuotaResetAt int64  `json:"quota_reset_at"`
	ExhaustedAt  int64  `json:"exhausted_at"`
}

type kunAccountExhaustion struct {
	At      int64 `json:"at"`
	RetryAt int64 `json:"retry_at"`
}

var kunAccountsMu sync.Mutex
var kunAccountReports sync.Map

// Keep account discovery off the heartbeat action path. At most one report
// per daemon/runtime may be in flight; a slow server cannot build a backlog.
func (d *Daemon) kunScheduleAccounts(ctx context.Context, runtimeID string) {
	if os.Getenv("MULTICA_KUN_ACCOUNT_SWITCH") != "1" {
		return
	}
	key := struct {
		daemon  *Daemon
		runtime string
	}{d, runtimeID}
	if _, loaded := kunAccountReports.LoadOrStore(key, true); loaded {
		return
	}
	go func() {
		defer kunAccountReports.Delete(key)
		reportCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		d.kunReportAccounts(reportCtx, runtimeID)
	}()
}

func kunAccountHome(home, cli string, slot int) string {
	if slot == 1 {
		return filepath.Join(home, "."+cli)
	}
	return filepath.Join(home, "."+cli+"-account"+strconv.Itoa(slot))
}

func kunAccountEnvKey(provider string) string {
	switch provider {
	case "claude":
		return "CLAUDE_CONFIG_DIR"
	case "dsh":
		return "DSH_HOME"
	}
	return ""
}

func kunAccountStatePath(home string) string {
	return filepath.Join(home, ".multica", "kun-account-exhaustion.json")
}

func kunReadAccountState(home string) map[string]kunAccountExhaustion {
	state := map[string]kunAccountExhaustion{}
	if raw, err := os.ReadFile(kunAccountStatePath(home)); err == nil {
		_ = json.Unmarshal(raw, &state)
	}
	if state == nil {
		state = map[string]kunAccountExhaustion{}
	}
	return state
}

// Only file existence is inspected, never credential contents or the Keychain.
// SignedIn is a discovery hint, not an authentication/validity check.
func kunAccountSignedIn(path, cli string) bool {
	witness := ".credentials.json"
	if cli == "dsh" {
		witness = ".credentials.yaml"
	}
	info, err := os.Stat(filepath.Join(path, witness))
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

func kunProbeAccounts(home string) []kunAccount {
	kunAccountsMu.Lock()
	defer kunAccountsMu.Unlock()
	state := kunReadAccountState(home)
	rows := []kunAccount{}
	for _, cli := range []string{"claude", "dsh"} {
		for n := 1; n <= 32; n++ {
			path := kunAccountHome(home, cli, n)
			info, err := os.Stat(path)
			if err != nil || !info.IsDir() {
				continue
			}
			exhausted := state[path]
			rows = append(rows, kunAccount{CLI: cli, Account: n, Home: path, SignedIn: kunAccountSignedIn(path, cli), ExhaustedAt: exhausted.At, QuotaResetAt: exhausted.RetryAt})
		}
	}
	return rows
}

// The configured account wins over custom_env. Auto-switching is explicit;
// it selects the next signed-in account only after a proven quota failure.
// No task is replayed and no running process or agent configuration is mutated.
func kunApplyAccount(provider string, raw json.RawMessage, env map[string]string, home string) error {
	if os.Getenv("MULTICA_KUN_ACCOUNT_SWITCH") != "1" || kunAccountEnvKey(provider) == "" {
		return nil
	}
	var config map[string]json.RawMessage
	if err := json.Unmarshal(raw, &config); err != nil {
		return nil
	}
	var slots struct {
		Active     int   `json:"active_account"`
		Accounts   []int `json:"accounts"`
		AutoSwitch bool  `json:"auto_switch"`
	}
	if err := json.Unmarshal(config[provider+"_slots"], &slots); err != nil {
		if len(config[provider+"_slots"]) == 0 {
			return nil
		}
		return fmt.Errorf("invalid %s account settings", provider)
	}
	if slots.Active == 0 {
		return nil
	}
	if slots.Active < 1 || slots.Active > 32 {
		return fmt.Errorf("account slot must be 1–32")
	}
	if !filepath.IsAbs(home) {
		return fmt.Errorf("account home is unavailable")
	}
	path := kunAccountHome(home, provider, slots.Active)
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("selected %s account slot %d is unavailable", provider, slots.Active)
	}
	if slots.AutoSwitch {
		kunAccountsMu.Lock()
		state := kunReadAccountState(home)
		kunAccountsMu.Unlock()
		now := time.Now().Unix()
		if state[path].RetryAt > now {
			// Start after active, then wrap. Invalid/missing/unsigned slots are ignored.
			start := 0
			for i, slot := range slots.Accounts {
				if slot == slots.Active {
					start = i + 1
					break
				}
			}
			for i := 0; i < len(slots.Accounts); i++ {
				slot := slots.Accounts[(start+i)%len(slots.Accounts)]
				if slot < 1 || slot > 32 {
					continue
				}
				candidate := kunAccountHome(home, provider, slot)
				if state[candidate].RetryAt <= now && kunAccountSignedIn(candidate, provider) {
					path = candidate
					break
				}
			}
		}
	}
	// All exhausted: still run the configured account. This is not a circuit
	// breaker; the CLI remains authoritative about whether the account can run.
	env[kunAccountEnvKey(provider)] = path
	return nil
}

// Record the FINAL backend error and the frozen execution environment, rather
// than re-resolving settings or classifying agent-authored output/comments.
func kunRecordAccountQuota(home, provider string, env map[string]string, result agent.Result, now time.Time) error {
	key := kunAccountEnvKey(provider)
	if os.Getenv("MULTICA_KUN_ACCOUNT_SWITCH") != "1" || key == "" || result.Status != "failed" {
		return nil
	}
	if taskfailure.Classify(result.Error) != taskfailure.ReasonAgentProviderQuotaLimit {
		return nil
	}
	path := env[key]
	if path == "" {
		path = os.Getenv(key)
	}
	if path == "" {
		path = kunAccountHome(home, provider, 1)
	}
	if !filepath.IsAbs(path) || !filepath.IsAbs(home) {
		return nil
	}
	kunAccountsMu.Lock()
	defer kunAccountsMu.Unlock()
	state := kunReadAccountState(home)
	// Official v0.9.0 Result has no quota-reset timestamp. A short, explicit
	// retry window avoids making an unknown provider reset a permanent ban.
	state[filepath.Clean(path)] = kunAccountExhaustion{At: now.Unix(), RetryAt: now.Add(5 * time.Minute).Unix()}
	dir := filepath.Dir(kunAccountStatePath(home))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "kun-accounts-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err = tmp.Chmod(0600); err == nil {
		_, err = tmp.Write(raw)
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), kunAccountStatePath(home))
}

func (d *Daemon) kunReportAccounts(ctx context.Context, runtimeID string) {
	if os.Getenv("MULTICA_KUN_ACCOUNT_SWITCH") != "1" {
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	// Separate additive endpoint leaves the official heartbeat protocol intact.
	if err := d.client.postJSON(ctx, "/api/daemon/runtimes/"+runtimeID+"/kun-accounts", map[string]any{"accounts": kunProbeAccounts(home)}, nil); err != nil {
		d.logger.Debug("account discovery report failed")
	}
}

func (d *Daemon) kunPrepareTaskAccount(provider string, task Task, env map[string]string) error {
	if task.Agent == nil {
		return nil
	}
	home, _ := os.UserHomeDir()
	return kunApplyAccount(provider, task.Agent.RuntimeConfig, env, home)
}

func (d *Daemon) kunRecordTaskAccount(provider string, env map[string]string, result agent.Result) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	if err := kunRecordAccountQuota(home, provider, env, result, time.Now()); err != nil {
		d.logger.Warn("failed to record account exhaustion")
	}
}
