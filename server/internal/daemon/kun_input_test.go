package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/pkg/agent"
)

func TestKunInputTransportAndReceipt(t *testing.T) {
	t.Setenv("MULTICA_KUN_INTERRUPT_INPUT", "1")
	var claims atomic.Int32
	acknowledged := make(chan bool, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/claim") {
			if claims.Add(1) == 1 {
				json.NewEncoder(w).Encode(map[string]string{"id": "input-1", "content": "check state first", "mode": "interrupt"})
			} else {
				w.Write([]byte(`{}`))
			}
			return
		}
		var ack struct {
			Delivered bool `json:"delivered"`
		}
		if json.NewDecoder(r.Body).Decode(&ack) != nil {
			t.Error("invalid acknowledgement")
		}
		acknowledged <- ack.Delivered
		w.Write([]byte(`{}`))
	}))
	defer server.Close()
	backend, err := agent.New("pi", agent.Config{})
	if err != nil {
		t.Fatal(err)
	}
	d := &Daemon{client: NewClient(server.URL)}
	session := &agent.Session{SupplementReady: func() bool { return true }, Supplement: func(_ context.Context, prompt string) error {
		if !strings.HasPrefix(prompt, agent.KunInterruptPrefix) || !strings.Contains(prompt, "check state first") {
			t.Errorf("bad input: %q", prompt)
		}
		return nil
	}}
	stop := d.kunRunInput(t.Context(), backend, session, "task-1")
	defer stop()
	select {
	case delivered := <-acknowledged:
		if !delivered {
			t.Fatal("missing delivery acknowledgement")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("input loop did not deliver")
	}
}
func TestKunInputRepairAndDefaultRemainDisabled(t *testing.T) {
	backend, _ := agent.New("pi", agent.Config{})
	t.Setenv("MULTICA_KUN_INTERRUPT_INPUT", "")
	if kunInputBackend(t.Context(), backend) != backend {
		t.Fatal("default changes backend")
	}
	t.Setenv("MULTICA_KUN_INTERRUPT_INPUT", "1")
	if kunInputBackend(kunDisableRunInput(t.Context()), backend) != backend {
		t.Fatal("repair backend wrapped")
	}
	for _, provider := range []string{"claude", "codex", "pi"} {
		b, _ := agent.New(provider, agent.Config{})
		if kunInputBackend(t.Context(), b) == b {
			t.Fatalf("missing hook: %s", provider)
		}
	}
	omp, _ := agent.NewRuntime("omp", agent.Config{})
	if kunInputBackend(t.Context(), omp) != omp {
		t.Fatal("unsupported omp wrapped")
	}
}
