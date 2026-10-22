package codex

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestHostDispatchSettleRetainsCancelledWorkerResult(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	h := hostTestDispatch(ctx, func(ctx context.Context, call seam.ToolCall) (seam.ToolResult, error) {
		close(started)
		<-ctx.Done()
		return seam.ToolResult{ToolCallID: call.ID, Content: seam.TextContent("cancelled worker")}, ctx.Err()
	})
	a := &Adapter{log: hostTestLogger()}
	sink := &hostTestSink{}
	var seq int64
	var reply any
	var replyErr error
	if err := h.request(a, hostTestRequest("thread-1", "turn-1", "call-1", "fs", `{}`, func(v any, err error) { reply, replyErr = v, err }), sink, &seq, "message-1"); err != nil {
		t.Fatal(err)
	}
	<-started
	if err := h.settle(a, sink, &seq, "message-1"); err != nil {
		t.Fatal(err)
	}
	if h.inFlight != 0 || reply == nil || replyErr != nil {
		t.Fatalf("cancelled result was not settled: in_flight=%d reply=%#v err=%v", h.inFlight, reply, replyErr)
	}
	if seq != 2 || len(sink.events) != 2 || sink.events[0].Sequence != 0 || sink.events[1].Sequence != 1 || sink.events[0].EventType != seam.StreamToolStarted || sink.events[1].EventType != seam.StreamToolCompleted {
		t.Fatalf("settlement did not emit started then completed: %#v", sink.events)
	}
}
