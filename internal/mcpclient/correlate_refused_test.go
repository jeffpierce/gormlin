package mcpclient

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// A legacy-SSE question that arrives while calls from two conversations are in
// flight is refused, and that refusal is marked on both calls. If one of them
// then returns, a later question with nothing on the wire saying which call it
// is for must not be tied to the call that is left: that call was already told
// it was refused, so no call in flight can own the question. It is refused with
// a plain cause instead. Two conversations in flight still read as before, and
// a call that starts afterwards, unrefused, owns the questions sent while it
// alone is in flight.
func TestUnattributedRequestIsNotTiedToACallAlreadyRefused(t *testing.T) {
	tracker := &callTracker{calls: map[*trackedCall]struct{}{}}
	first := tracker.begin(context.Background(), tools.ExecutionContext{OperationID: "op-first", ToolCallID: "first"})
	second := tracker.begin(context.Background(), tools.ExecutionContext{OperationID: "op-second", ToolCallID: "second"})

	if corr, _, cause := tracker.correlate(context.Background(), nil); corr != nil || cause != "unrelated_request_during_several_conversations" {
		t.Fatalf("two conversations: correlation %v, cause %q", corr, cause)
	}
	tracker.refuseUnrelated("asked a question")
	if first.refused() == "" || second.refused() == "" {
		t.Fatal("the refusal is marked on every call in flight")
	}
	tracker.end(first)

	corr, release, cause := tracker.correlate(context.Background(), nil)
	release()
	if corr != nil {
		t.Fatalf("a later question was tied to %q, which was already refused", corr.toolCall)
	}
	if cause != "every_tool_call_in_flight_refused" {
		t.Fatalf("cause = %q, want every_tool_call_in_flight_refused", cause)
	}
	sentence := refusalSentence(cause)
	if strings.HasPrefix(sentence, "Gormlin refused the request:") || !strings.Contains(sentence, "already refused") {
		t.Fatalf("the cause must read as a plain sentence: %q", sentence)
	}

	// While another conversation's call is in flight beside it, nothing on the
	// wire says which call a question is for, as before.
	other := tracker.begin(context.Background(), tools.ExecutionContext{OperationID: "op-other", ToolCallID: "other"})
	if corr, release, cause := tracker.correlate(context.Background(), nil); corr != nil || cause != "unrelated_request_during_several_conversations" {
		release()
		t.Fatalf("two conversations again: correlation %v, cause %q", corr, cause)
	}
	tracker.end(other)
	tracker.end(second)

	// A call that starts afterwards was never refused, so it owns a question
	// sent while it alone is in flight.
	third := tracker.begin(context.Background(), tools.ExecutionContext{OperationID: "op-third", ToolCallID: "third"})
	corr, release, cause = tracker.correlate(context.Background(), nil)
	release()
	if corr == nil || corr.call != third || cause != "" {
		t.Fatalf("the unrefused call: correlation %v, cause %q", corr, cause)
	}
}
