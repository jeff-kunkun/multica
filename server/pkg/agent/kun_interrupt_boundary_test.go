package agent

import (
	"context"
	"testing"
)

func TestKunInterruptPreservesTerminalBoundary(t *testing.T) {
	r := &kunRestartSteerRun{current: &Session{TerminalObserved: func() bool { return true }}}
	if !r.terminalObserved() {
		t.Fatal("completed provider lost its cleanup handoff")
	}
	r.pending = &kunRestartSteerRequest{}
	if r.terminalObserved() {
		t.Fatal("interrupted process ended the enclosing run")
	}
}

func TestKunInterruptProgressUsageIncludesPreviousProcess(t *testing.T) {
	b := kunFakeBackend()
	r := &kunRestartSteerRun{backend: b, ctx: t.Context(), usage: map[string]TokenUsage{"m": {InputTokens: 3, CostUSDTicks: 7}}}
	var reported map[string]TokenUsage
	if err := r.launch("resume", ExecOptions{OnUsage: func(usage map[string]TokenUsage) { reported = usage }}); err != nil {
		t.Fatal(err)
	}
	defer r.cancel()
	opts := <-b.calls
	opts.OnUsage(map[string]TokenUsage{"m": {InputTokens: 2, CostUSDTicks: 5}})
	if reported["m"].InputTokens != 5 || reported["m"].CostUSDTicks != 12 {
		t.Fatal(reported)
	}
}

func TestKunInterruptNamespacesToolCallsAcrossProcesses(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b := &kunToolBackend{}
	session, err := (&kunRestartSteerBackend{inner: b}).Execute(ctx, "start", ExecOptions{})
	if err != nil {
		t.Fatal(err)
	}
	first := <-session.Messages
	if err := session.Supplement(t.Context(), KunInterruptPrefix+"change"); err != nil {
		t.Fatal(err)
	}
	var second Message
	for second.Type != MessageToolUse {
		second = <-session.Messages
	}
	if first.CallID == second.CallID {
		t.Fatal("restarted provider reused transcript tool identity")
	}
	cancel()
	for range session.Messages {
	}
	<-session.Result
}

type kunToolBackend struct{}

func (*kunToolBackend) Execute(ctx context.Context, _ string, _ ExecOptions) (*Session, error) {
	messages := make(chan Message, 1)
	result := make(chan Result, 1)
	messages <- Message{Type: MessageToolUse, SessionID: "same", CallID: "tool-0"}
	go func() {
		<-ctx.Done()
		close(messages)
		result <- Result{Status: "cancelled", SessionID: "same"}
		close(result)
	}()
	return &Session{Messages: messages, Result: result}, nil
}
