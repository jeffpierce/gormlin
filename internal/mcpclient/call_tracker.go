package mcpclient

import (
	"context"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// trackedCall is one agent tool call in flight on a session. A request the
// server makes of Gormlin during the call belongs to that call's conversation.
type trackedCall struct {
	execution tools.ExecutionContext
	ctx       context.Context
	done      chan struct{}
}

type callTracker struct {
	mu    sync.Mutex
	calls map[*trackedCall]struct{}
}

func (t *callTracker) begin(ctx context.Context, execution tools.ExecutionContext) *trackedCall {
	call := &trackedCall{execution: execution, ctx: ctx, done: make(chan struct{})}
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

// correlation is what a server's request belongs to: the conversation and
// operation of the agent's tool call, its workspace folder, and the lifetime
// after which an open question is cancelled.
type correlation struct {
	conversation seam.OpaqueID
	operation    seam.OpaqueID
	toolCall     string
	workspace    string
	ctx          context.Context
}

// forCall is the correlation of a request carried inside the call's own
// result (input rounds): its lifetime is the call's.
func forCall(call *trackedCall) *correlation {
	return newCorrelation(call.execution, call.ctx)
}

func newCorrelation(execution tools.ExecutionContext, ctx context.Context) *correlation {
	corr := &correlation{operation: execution.OperationID, toolCall: execution.ToolCallID, workspace: execution.WorkspaceRoot, ctx: ctx}
	if execution.AcceptedOrigin != nil {
		corr.conversation = execution.AcceptedOrigin.ConversationID
	}
	return corr
}

// correlate ties a request the server sends on its own (protocols before
// input rounds) to the tool call it serves. The transport does not say which
// call a request came from, so the rule is: every call in flight must belong
// to one operation. The request then belongs to that operation and lives
// until the server withdraws it or every one of those calls has ended (a
// stopped turn ends them all). With no call in flight, or calls from several
// operations, there is no single conversation to ask in, and the cause says so.
func (t *callTracker) correlate(requestCtx context.Context) (*correlation, func(), string) {
	t.mu.Lock()
	candidates := make([]*trackedCall, 0, len(t.calls))
	for call := range t.calls {
		candidates = append(candidates, call)
	}
	t.mu.Unlock()
	if len(candidates) == 0 {
		return nil, func() {}, "no_tool_call_in_flight"
	}
	first := candidates[0]
	for _, call := range candidates[1:] {
		if call.execution.OperationID != first.execution.OperationID {
			return nil, func() {}, "tool_calls_from_several_operations_in_flight"
		}
	}
	ctx, cancel := context.WithCancel(requestCtx)
	go func() {
		for _, call := range candidates {
			select {
			case <-call.done:
			case <-ctx.Done():
				return
			}
		}
		cancel()
	}()
	return newCorrelation(first.execution, ctx), cancel, ""
}

// sharedWorkspace is the workspace folder every call in flight shares, for a
// roots request the server sends on its own; ok is false when they differ.
func (t *callTracker) sharedWorkspace() (workspace string, inFlight int, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	first := true
	for call := range t.calls {
		if first {
			workspace, first = call.execution.WorkspaceRoot, false
		} else if call.execution.WorkspaceRoot != workspace {
			return "", len(t.calls), false
		}
	}
	return workspace, len(t.calls), true
}

func refusalSentence(cause string) string {
	switch cause {
	case "no_tool_call_in_flight":
		return "Gormlin asks the person only during one of the agent's tool calls to this server, and none is in progress."
	case "tool_calls_from_several_operations_in_flight":
		return "Gormlin cannot tell which conversation this request belongs to: tool calls from several conversations are in progress on this server."
	case "no_operator_conversation":
		return "This tool call has no conversation where the person can be asked."
	case "no_question_surface":
		return "Gormlin has no place to show this question."
	}
	return "Gormlin refused the request: " + cause
}
