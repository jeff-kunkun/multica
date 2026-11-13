package agent

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const KunInterruptPrefix = "\x1eKUN_INTERRUPT\x1e"

func KunInputEnabled() bool { return os.Getenv("MULTICA_KUN_INTERRUPT_INPUT") == "1" }
func KunInputSupported(provider string) bool {
	if !KunInputEnabled() {
		return false
	}
	switch provider {
	case "claude", "codex", "pi":
		return true
	}
	return false
}

// KunWithInterrupt preserves provider supplements and adds cancel-and-resume input.
func KunWithInterrupt(backend Backend) Backend {
	if !KunInputEnabled() {
		return backend
	}
	if KunInputBackendSupported(backend) {
		return &kunRestartSteerBackend{inner: backend}
	}
	return backend
}
func KunInputBackendSupported(backend Backend) bool {
	switch b := backend.(type) {
	case *claudeBackend, *codexBackend:
		return KunInputEnabled()
	case *piBackend:
		return KunInputEnabled() && b.providerLabel != "omp"
	}
	return false
}

type kunRestartSteerBackend struct {
	inner Backend
}

var errKunRestartTurnEnded = errors.New("turn ended before the message could be delivered")

// kunRestartSteerNotice heads the resumed prompt. The model wrote nothing that
// says its process was stopped, so the prompt has to: whatever step was in
// flight may be half done.
const kunRestartSteerNotice = `[SESSION RESUMED] Your CLI process was stopped and restarted on this same session so the message below could reach you. The step you were in may be unfinished: check its state, then continue the original task with the message taken into account.

`

func (b *kunRestartSteerBackend) Execute(ctx context.Context, prompt string, opts ExecOptions) (*Session, error) {
	// Chat has no official task-supplement handshake; the patch negotiates
	// its own run-scoped input lease after the provider becomes ready.
	opts.EnableTaskSupplement = true
	r := &kunRestartSteerRun{
		backend:   b.inner,
		ctx:       ctx,
		opts:      opts,
		sessionID: opts.ResumeSessionID,
		started:   time.Now(),
		msgs:      make(chan Message, 256),
		result:    make(chan Result, 1),
	}
	if err := r.launch(prompt, opts); err != nil {
		return nil, err
	}
	first := r.current
	go r.forward()
	session := &Session{
		CleanupRequired: first.CleanupRequired,
		Supplement:      r.input,
		SupplementReady: r.ready,
		Messages:        r.msgs,
		Result:          r.result,
	}
	// A nil hook means something to the daemon (message-based accounting, no
	// terminal boundary), so the run offers a hook only where the backend
	// does. Every process of the run comes from the same backend.
	if first.ToolActivity != nil {
		session.ToolActivity = r.toolActivity
	}
	if first.InterruptBackgroundTools != nil {
		session.InterruptBackgroundTools = r.interruptBackgroundTools
	}
	if first.TerminalObserved != nil {
		session.TerminalObserved = r.terminalObserved
	}
	return session, nil
}

// kunRestartSteerRun is one task run that may span several CLI processes, all on
// one session. Only the last process's result ends the run.
type kunRestartSteerRun struct {
	backend Backend
	ctx     context.Context
	opts    ExecOptions
	started time.Time
	msgs    chan Message
	result  chan Result

	mu        sync.Mutex
	current   *Session
	cancel    context.CancelFunc
	sessionID string
	// live is set once the current process's model has produced something. A
	// message is only taken after that, so a second message cannot kill a
	// resumed process before the CLI has recorded the first in the session.
	live           bool
	pending        *kunRestartSteerRequest
	awaiting       *kunRestartSteerRequest
	resumed        bool
	continuityLost bool
	finished       bool
	usage          map[string]TokenUsage
}

type kunRestartSteerRequest struct {
	prompt string
	done   chan error
}

func (r *kunRestartSteerRun) launch(prompt string, opts ExecOptions) error {
	procCtx, cancel := context.WithCancel(r.ctx)
	if report := opts.OnUsage; report != nil {
		r.mu.Lock()
		prior := make(map[string]TokenUsage, len(r.usage))
		for model, usage := range r.usage {
			prior[model] = usage
		}
		r.mu.Unlock()
		opts.OnUsage = func(current map[string]TokenUsage) {
			total := make(map[string]TokenUsage, len(prior)+len(current))
			for model, usage := range prior {
				total[model] = usage
			}
			for model, usage := range current {
				total[model] = kunSumUsage(total[model], usage)
			}
			report(total)
		}
	}
	session, err := r.backend.Execute(procCtx, prompt, opts)
	if err != nil {
		cancel()
		return err
	}
	r.mu.Lock()
	r.current, r.cancel, r.live = session, cancel, false
	r.mu.Unlock()
	return nil
}

func (r *kunRestartSteerRun) forward() {
	for generation := 0; ; generation++ {
		r.mu.Lock()
		session, cancel := r.current, r.cancel
		r.mu.Unlock()

		confirmed := false
		for msg := range session.Messages {
			if msg.CallID != "" {
				msg.CallID = "kun-" + strconv.Itoa(generation) + ":" + msg.CallID
			}
			r.mu.Lock()
			if msg.Type == MessageText || msg.Type == MessageThinking || msg.Type == MessageToolUse {
				r.live = true
			}
			if msg.SessionID != "" {
				if r.resumed && msg.SessionID != r.sessionID {
					cancel()
					r.continuityLost = true
				} else {
					r.sessionID = msg.SessionID
					confirmed = true
				}
			}
			if r.awaiting != nil && r.live && confirmed && !r.continuityLost {
				r.awaiting.done <- nil
				r.awaiting = nil
			}
			continuityLost := r.continuityLost
			r.mu.Unlock()
			if !continuityLost {
				r.send(msg)
			}
		}
		res := <-session.Result
		cancel()

		r.mu.Lock()
		if res.SessionID != "" {
			if r.resumed && res.SessionID != r.sessionID {
				r.continuityLost = true
			} else {
				r.sessionID = res.SessionID
			}
		}
		if r.continuityLost || (r.resumed && (res.ResumeRejected || res.ResumeRejectedTransient)) {
			// Do not invite the daemon's fresh-session fallback after a true
			// interruption: continuing this exact conversation is the contract.
			if res.Status != "cleanup_unconfirmed" {
				res.Status = "failed"
			}
			res.Error = "kun interrupt could not preserve conversation continuity"
			res.ResumeRejected, res.ResumeRejectedTransient = false, false
			res.SessionID = r.sessionID
		}
		if r.awaiting != nil {
			if res.Status == "completed" && res.SessionID == r.sessionID {
				r.awaiting.done <- nil
			} else {
				r.awaiting.done <- errKunRestartTurnEnded
			}
			r.awaiting = nil
		}
		r.addUsage(res)
		req := r.pending
		r.pending = nil
		if req == nil || r.continuityLost || r.ctx.Err() != nil || res.Status == "cleanup_unconfirmed" || res.ResumeRejected {
			r.finished = true
			r.mu.Unlock()
			if req != nil {
				req.done <- errKunRestartTurnEnded
			}
			r.finish(res)
			return
		}
		sessionID := r.sessionID
		r.resumed, r.awaiting = true, req
		r.mu.Unlock()

		opts := r.opts
		opts.ResumeSessionID = sessionID
		opts.ResumeExpected = true
		opts.ResumeContinuityNotice = ""
		// The resumed session already holds the brief.
		opts.SystemPrompt = ""
		if opts.Timeout > 0 {
			opts.Timeout -= time.Since(r.started)
			if opts.Timeout <= 0 {
				r.mu.Lock()
				r.finished = true
				r.awaiting = nil
				r.mu.Unlock()
				req.done <- context.DeadlineExceeded
				res.Status = "timeout"
				r.finish(res)
				return
			}
		}
		if err := r.launch(req.prompt, opts); err != nil {
			r.mu.Lock()
			r.finished = true
			r.mu.Unlock()
			req.done <- err
			res.Status = "failed"
			res.Error = "restart for the added message failed"
			r.finish(res)
			return
		}
		r.send(Message{Type: MessageStatus, Status: "running", SessionID: sessionID})
	}
}

func (r *kunRestartSteerRun) send(msg Message) {
	select {
	case r.msgs <- msg:
	case <-r.ctx.Done():
	}
}

func (r *kunRestartSteerRun) addUsage(res Result) {
	if len(res.Usage) == 0 {
		return
	}
	if r.usage == nil {
		r.usage = make(map[string]TokenUsage, len(res.Usage))
	}
	for model, u := range res.Usage {
		r.usage[model] = kunSumUsage(r.usage[model], u)
	}
}

func kunSumUsage(a, b TokenUsage) TokenUsage {
	a.InputTokens += b.InputTokens
	a.OutputTokens += b.OutputTokens
	a.CacheReadTokens += b.CacheReadTokens
	a.CacheWriteTokens += b.CacheWriteTokens
	a.CostUSDTicks += b.CostUSDTicks
	return a
}

// finish reports the last process's result with the whole run's totals. The
// caller holds no lock.
func (r *kunRestartSteerRun) finish(res Result) {
	r.mu.Lock()
	res.Usage = r.usage
	if res.SessionID == "" {
		res.SessionID = r.sessionID
	}
	r.mu.Unlock()
	res.DurationMs = time.Since(r.started).Milliseconds()
	close(r.msgs)
	r.result <- res
	close(r.result)
}

func (r *kunRestartSteerRun) ready() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished || r.pending != nil || r.awaiting != nil {
		return false
	}
	if r.live && r.sessionID != "" {
		return true
	}
	return r.current.SupplementReady != nil && r.current.SupplementReady()
}

// supplement stops the running CLI and resumes its session with prompt. It
// returns after the resumed provider confirms the same session and makes progress.
func (r *kunRestartSteerRun) input(ctx context.Context, prompt string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.HasPrefix(prompt, KunInterruptPrefix) {
		return r.supplement(ctx, strings.TrimPrefix(prompt, KunInterruptPrefix))
	}
	r.mu.Lock()
	if r.finished || r.pending != nil || r.awaiting != nil {
		r.mu.Unlock()
		return errKunRestartTurnEnded
	}
	s := r.current
	r.mu.Unlock()
	if s.Supplement == nil {
		return errors.New("provider does not support supplements")
	}
	return s.Supplement(ctx, prompt)
}

func (r *kunRestartSteerRun) supplement(ctx context.Context, prompt string) error {
	r.mu.Lock()
	if r.finished || r.pending != nil || r.awaiting != nil || !r.live || r.sessionID == "" {
		r.mu.Unlock()
		return errKunRestartTurnEnded
	}
	req := &kunRestartSteerRequest{prompt: kunRestartSteerNotice + prompt, done: make(chan error, 1)}
	r.pending = req
	r.cancel()
	r.mu.Unlock()
	select {
	case err := <-req.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *kunRestartSteerRun) session() *Session {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.current
}

func (r *kunRestartSteerRun) toolActivity() (int32, time.Duration) {
	if s := r.session(); s.ToolActivity != nil {
		return s.ToolActivity()
	}
	return 0, 0
}

func (r *kunRestartSteerRun) interruptBackgroundTools() bool {
	if s := r.session(); s.InterruptBackgroundTools != nil {
		return s.InterruptBackgroundTools()
	}
	return false
}

func (r *kunRestartSteerRun) terminalObserved() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.finished || (r.pending == nil && r.current.TerminalObserved != nil && r.current.TerminalObserved())
}
