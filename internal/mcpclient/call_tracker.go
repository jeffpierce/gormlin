package mcpclient

import (
	"context"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// trackedCall is one agent tool call in flight on a session. A request the
// server makes of Gormlin during the call belongs to that call's conversation.
type trackedCall struct {
	execution tools.ExecutionContext
	// ctx ends when the turn stops the call; done closes when the call returns.
	ctx    context.Context
	done   chan struct{}
	asking callAsking

	mu sync.Mutex
	// tokens are the progress tokens of the call's rounds: a server request
	// carried on one of their response streams belongs to this call.
	tokens map[string]bool
	// refusal is the plain sentence the call fails with when Gormlin refused
	// a request of the server's that it could not tie to one conversation.
	refusal string
	// answers are Gormlin's answers to the server's own requests during the
	// call, each closed once handed to the transport.
	answers map[string]<-chan struct{}
	// notes are host-authored lines added to the call's result (sampling).
	notes []string
}

type callTracker struct {
	mu    sync.Mutex
	calls map[*trackedCall]struct{}
}

func (t *callTracker) begin(ctx context.Context, execution tools.ExecutionContext) *trackedCall {
	call := &trackedCall{execution: execution, ctx: ctx, done: make(chan struct{}), tokens: map[string]bool{}, answers: map[string]<-chan struct{}{}}
	t.mu.Lock()
	t.calls[call] = struct{}{}
	t.mu.Unlock()
	return call
}

func (t *callTracker) end(call *trackedCall) {
	t.mu.Lock()
	if _, ok := t.calls[call]; ok {
		delete(t.calls, call)
		close(call.done)
	}
	t.mu.Unlock()
}

func (t *callTracker) snapshot() []*trackedCall {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]*trackedCall, 0, len(t.calls))
	for call := range t.calls {
		out = append(out, call)
	}
	return out
}

func (t *callTracker) byToken(token string) *trackedCall {
	for _, call := range t.snapshot() {
		call.mu.Lock()
		owns := call.tokens[token]
		call.mu.Unlock()
		if owns {
			return call
		}
	}
	return nil
}

func (c *trackedCall) addToken(token string) {
	c.mu.Lock()
	c.tokens[token] = true
	c.mu.Unlock()
}

func (c *trackedCall) refuse(sentence string) {
	c.mu.Lock()
	if c.refusal == "" {
		c.refusal = sentence
	}
	c.mu.Unlock()
}

func (c *trackedCall) note(line string) {
	c.mu.Lock()
	c.notes = append(c.notes, line)
	c.mu.Unlock()
}

func (c *trackedCall) takeNotes() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.notes...)
}

func (c *trackedCall) refused() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.refusal
}

// expectAnswer records an answer to the server's own request that a stopped
// call must hand over before the call itself is cancelled.
func (c *trackedCall) expectAnswer(key string, delivered <-chan struct{}) {
	c.mu.Lock()
	c.answers[key] = delivered
	c.mu.Unlock()
}

// settleAnswers waits, up to limit, until every answer the call owes the
// server has been handed to the transport; it returns the keys still owed.
// A stopped call settles first and cancels after, so on a protocol before
// input rounds the server reads the person's cancel before the call's.
func (c *trackedCall) settleAnswers(limit time.Duration) (owed int, late []string) {
	c.mu.Lock()
	pending := make(map[string]<-chan struct{}, len(c.answers))
	for key, ch := range c.answers {
		pending[key] = ch
	}
	c.mu.Unlock()
	deadline, stop := context.WithTimeout(context.Background(), limit)
	defer stop()
	for key, ch := range pending {
		select {
		case <-ch:
		case <-deadline.Done():
			late = append(late, key)
		}
	}
	return len(pending), late
}

// answerSettleLimit bounds how long a stopped call waits to hand the server
// its answers before cancelling anyway.
const answerSettleLimit = 2 * time.Second

// settle runs when the turn stops a call, before its SDK request is cancelled.
func (r *serverRequests) settle(call *trackedCall) {
	started := time.Now()
	owed, late := call.settleAnswers(answerSettleLimit)
	for _, key := range late {
		r.observer.forgetDelivery(key)
	}
	if owed > 0 {
		r.log.Info("mcp client stopped call answered the server first", "module", "mcp.client", "receipt", true,
			"server", r.server, "generation", r.generation, "operation_id", call.execution.OperationID,
			"tool_call_id", call.execution.ToolCallID, "answers_owed", owed, "answers_late", len(late),
			"wait_ms", time.Since(started).Milliseconds(), "effect", "the call itself is cancelled after")
	}
}
