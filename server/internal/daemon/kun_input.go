package daemon

import (
	"context"
	"time"

	"github.com/multica-ai/multica/server/pkg/agent"
)

type kunInputDisabledKey struct{}

func kunDisableRunInput(ctx context.Context) context.Context {
	return context.WithValue(ctx, kunInputDisabledKey{}, true)
}
func kunInputBackend(ctx context.Context, backend agent.Backend) agent.Backend {
	if ctx.Value(kunInputDisabledKey{}) == true {
		return backend
	}
	return agent.KunWithInterrupt(backend)
}

// kunRunInput uses the official authenticated client, provider supplement
// contract and run lifecycle. Joining before terminal reporting keeps receipts
// ordered with completion; an ambiguous delivery is never automatically retried.
func (d *Daemon) kunRunInput(parent context.Context, backend agent.Backend, session *agent.Session, taskID string) func() {
	if parent.Value(kunInputDisabledKey{}) == true || !agent.KunInputBackendSupported(backend) || session.Supplement == nil || session.SupplementReady == nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			if session.SupplementReady() {
				var input struct {
					ID      string `json:"id"`
					Content string `json:"content"`
					Mode    string `json:"mode"`
				}
				path := "/api/daemon/tasks/" + taskID + "/kun-input"
				claimCtx, stop := context.WithTimeout(ctx, 5*time.Second)
				err := d.client.postJSON(claimCtx, path+"/claim", struct{}{}, &input)
				stop()
				if err == nil && input.ID != "" {
					prompt := formatTaskSupplementInstruction("member", "", input.Content, nil)
					if input.Mode == "interrupt" {
						prompt = agent.KunInterruptPrefix + prompt
					}
					deliveryCtx, end := context.WithTimeout(ctx, 45*time.Second)
					err = session.Supplement(deliveryCtx, prompt)
					end()
					ackCtx, endAck := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
					_ = d.client.postJSON(ackCtx, path+"/ack", map[string]any{"id": input.ID, "delivered": err == nil}, nil)
					endAck()
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return func() { cancel(); <-done }
}
