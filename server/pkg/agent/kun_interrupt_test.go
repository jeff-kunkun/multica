package agent

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type kunTestBackend struct {
	calls           chan ExecOptions
	prompts         chan string
	stopped         atomic.Bool
	result          Result
	ordinary        chan string
	blockSupplement bool
	changeResumeID  bool
}

func (b *kunTestBackend) Execute(ctx context.Context, prompt string, opts ExecOptions) (*Session, error) {
	b.calls <- opts
	b.prompts <- prompt
	messages := make(chan Message, 2)
	result := make(chan Result, 1)
	id := opts.ResumeSessionID
	if id == "" {
		id = "same-session"
	} else if b.changeResumeID {
		id = "unexpected-new-session"
	}
	messages <- Message{Type: MessageText, Content: "working", SessionID: id}
	go func() {
		<-ctx.Done()
		b.stopped.Store(true)
		close(messages)
		res := b.result
		if res.Status == "" {
			res.Status = "cancelled"
		}
		res.SessionID = id
		res.Usage = map[string]TokenUsage{"m": {InputTokens: 3}}
		result <- res
		close(result)
	}()
	return &Session{CleanupRequired: true, Messages: messages, Result: result, SupplementReady: func() bool { return true }, Supplement: func(_ context.Context, s string) error {
		b.ordinary <- s
		if b.blockSupplement {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}}, nil
}
func kunTestRun(t *testing.T, b *kunTestBackend) (*Session, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	session, err := (&kunRestartSteerBackend{inner: b}).Execute(ctx, "original", ExecOptions{SystemPrompt: "brief"})
	if err != nil {
		t.Fatal(err)
	}
	<-session.Messages
	return session, cancel
}
func kunFakeBackend() *kunTestBackend {
	return &kunTestBackend{calls: make(chan ExecOptions, 10), prompts: make(chan string, 10), ordinary: make(chan string, 10)}
}
func TestKunInterruptResumesSameSessionAfterCleanup(t *testing.T) {
	b := kunFakeBackend()
	session, cancel := kunTestRun(t, b)
	<-b.calls
	<-b.prompts
	if !session.CleanupRequired {
		t.Fatal("lost cleanup contract")
	}
	if err := session.Supplement(t.Context(), "ordinary"); err != nil {
		t.Fatal(err)
	}
	if <-b.ordinary != "ordinary" {
		t.Fatal("supplement changed")
	}
	if err := session.Supplement(t.Context(), KunInterruptPrefix+"new instruction"); err != nil {
		t.Fatal(err)
	}
	opts := <-b.calls
	if !b.stopped.Load() || opts.ResumeSessionID != "same-session" || !opts.ResumeExpected || opts.SystemPrompt != "" {
		t.Fatalf("unsafe resume: %+v", opts)
	}
	if prompt := <-b.prompts; !strings.Contains(prompt, "new instruction") || !strings.Contains(prompt, "unfinished") {
		t.Fatal(prompt)
	}
	cancel()
	for range session.Messages {
	}
	res := <-session.Result
	if res.Usage["m"].InputTokens != 6 {
		t.Fatalf("usage not accumulated: %+v", res)
	}
	if session.SupplementReady() {
		t.Fatal("ended run is ready")
	}
}
func TestKunInterruptRefusesUnconfirmedCleanup(t *testing.T) {
	b := kunFakeBackend()
	b.result.Status = "cleanup_unconfirmed"
	session, _ := kunTestRun(t, b)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := session.Supplement(ctx, KunInterruptPrefix+"stop"); err == nil {
		t.Fatal("unsafe resume accepted")
	}
	for range session.Messages {
	}
	if res := <-session.Result; res.Status != "cleanup_unconfirmed" {
		t.Fatal(res)
	}
	if len(b.calls) != 1 {
		t.Fatal("new process launched")
	}
}
func TestKunInterruptCancelledInputDoesNotStopRun(t *testing.T) {
	b := kunFakeBackend()
	session, _ := kunTestRun(t, b)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := session.Supplement(ctx, KunInterruptPrefix+"stop"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if b.stopped.Load() {
		t.Fatal("cancelled request stopped provider")
	}
}
func TestKunInterruptDoesNotWaitForOrdinarySupplement(t *testing.T) {
	b := kunFakeBackend()
	b.blockSupplement = true
	session, cancel := kunTestRun(t, b)
	ordinaryDone := make(chan error, 1)
	go func() { ordinaryDone <- session.Supplement(t.Context(), "ordinary waiting for provider") }()
	<-b.ordinary
	ctx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	if err := session.Supplement(ctx, KunInterruptPrefix+"urgent"); err != nil {
		t.Fatal(err)
	}
	if err := <-ordinaryDone; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	cancel()
	for range session.Messages {
	}
	<-session.Result
}
func TestKunInterruptRejectsDifferentSession(t *testing.T) {
	b := kunFakeBackend()
	b.changeResumeID = true
	session, _ := kunTestRun(t, b)
	ctx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	if err := session.Supplement(ctx, KunInterruptPrefix+"urgent"); err == nil {
		t.Fatal("different session reported delivered")
	}
	for msg := range session.Messages {
		if msg.SessionID != "" && msg.SessionID != "same-session" {
			t.Fatal("unexpected session escaped to daemon", msg.SessionID)
		}
	}
	res := <-session.Result
	if res.Status != "failed" || res.ResumeRejected || res.SessionID != "same-session" {
		t.Fatalf("unsafe result: %+v", res)
	}
}
func TestKunInterruptDisabledIsIdentity(t *testing.T) {
	t.Setenv("MULTICA_KUN_INTERRUPT_INPUT", "")
	b := kunFakeBackend()
	if KunWithInterrupt(b) != b {
		t.Fatal("disabled wrapper changed backend")
	}
	if KunInputSupported("claude") {
		t.Fatal("disabled capability")
	}
}
