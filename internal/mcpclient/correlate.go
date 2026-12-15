package mcpclient

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// correlation is what a server's request belongs to: the conversation and
// operation of the agent's tool call, its workspace folder, and the lifetime
// after which an open question is cancelled.
type correlation struct {
	conversation seam.OpaqueID
	operation    seam.OpaqueID
	toolCall     string
	workspace    string
	ctx          context.Context
	// call is parked as waiting on the person while a question is open.
	call *trackedCall
}

// forCall is the correlation of a request carried inside the call's own
// result (input rounds): its lifetime is the call's.
func forCall(call *trackedCall) *correlation {
	return newCorrelation(call, call.ctx)
}

func newCorrelation(call *trackedCall, ctx context.Context) *correlation {
	execution := call.execution
	corr := &correlation{operation: execution.OperationID, toolCall: execution.ToolCallID, workspace: execution.WorkspaceRoot, ctx: ctx, call: call}
	if execution.AcceptedOrigin != nil {
		corr.conversation = execution.AcceptedOrigin.ConversationID
	}
	return corr
}

// correlate ties a request the server sends on its own (protocols before
// input rounds) to the tool call it serves:
//   - sent on a call's own response stream (streamable HTTP): that call;
//   - otherwise, every call in flight belonging to one operation: that
//     operation (one turn, so one conversation and one Stop), less any call
//     already refused for an earlier request it could not be tied to, whose
//     result already says so;
//   - otherwise there is no call, several conversations and nothing on the
//     wire says which one, or every call in flight was already refused: no
//     correlation, with the cause.
//
// The request lives until the server withdraws it or every call it may belong
// to has stopped or returned.
func (t *callTracker) correlate(requestCtx context.Context, meta mcp.Meta) (*correlation, func(), string) {
	if _, related := requestAnnotation(meta); related != "" {
		if call := t.byToken(related); call != nil {
			ctx, cancel := lifetime(requestCtx, []*trackedCall{call})
			return newCorrelation(call, ctx), cancel, ""
		}
	}
	inFlight := t.snapshot()
	if len(inFlight) == 0 {
		return nil, func() {}, "no_tool_call_in_flight"
	}
	if operations(inFlight) > 1 {
		return nil, func() {}, "unrelated_request_during_several_conversations"
	}
	candidates := make([]*trackedCall, 0, len(inFlight))
	for _, call := range inFlight {
		if call.refused() == "" {
			candidates = append(candidates, call)
		}
	}
	if len(candidates) == 0 {
		return nil, func() {}, "every_tool_call_in_flight_refused"
	}
	ctx, cancel := lifetime(requestCtx, candidates)
	return newCorrelation(candidates[0], ctx), cancel, ""
}

func lifetime(requestCtx context.Context, calls []*trackedCall) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(requestCtx)
	go func() {
		for _, call := range calls {
			select {
			case <-call.done:
			case <-call.ctx.Done():
			case <-ctx.Done():
				return
			}
		}
		cancel()
	}()
	return ctx, cancel
}

func operations(calls []*trackedCall) int {
	seen := map[seam.OpaqueID]bool{}
	for _, call := range calls {
		seen[call.execution.OperationID] = true
	}
	return len(seen)
}

// refuseUnrelated records on every call in flight the plain sentence its
// tool result says when a request the server sent could not be tied to one
// conversation. what names the request: "asked a question", "asked for its
// folders", "asked to run a model".
func (t *callTracker) refuseUnrelated(what string) string {
	calls := t.snapshot()
	sentence := fmt.Sprintf("This server %s while %s conversations were using it, and its protocol version cannot say which one it was for.",
		what, countWord(operations(calls)))
	for _, call := range calls {
		call.refuse(sentence)
	}
	return sentence
}

func countWord(n int) string {
	words := []string{"no", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten"}
	if n >= 0 && n < len(words) {
		return words[n]
	}
	return fmt.Sprint(n)
}

// sharedWorkspace is the workspace folder every call in flight shares, for a
// roots request the server sends on its own; ok is false when they differ.
func (t *callTracker) sharedWorkspace() (workspace string, inFlight int, ok bool) {
	calls := t.snapshot()
	for i, call := range calls {
		if i == 0 {
			workspace = call.execution.WorkspaceRoot
		} else if call.execution.WorkspaceRoot != workspace {
			return "", len(calls), false
		}
	}
	return workspace, len(calls), true
}

func refusalSentence(cause string) string {
	switch cause {
	case "no_tool_call_in_flight":
		return "Gormlin asks the person only during one of the agent's tool calls to this server, and none is in progress."
	case "no_operator_conversation":
		return "This tool call has no conversation where the person can be asked."
	case "no_question_surface":
		return "Gormlin has no place to show this question."
	case "every_tool_call_in_flight_refused":
		return "This server sent another request after Gormlin had already refused one for every tool call in progress, and its protocol version cannot say which call it is for."
	}
	return "Gormlin refused the request: " + cause
}
