package codex

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolprogress"
)

type nativeProgressSink struct {
	hostTestSink
	release chan struct{}
}

func (s *nativeProgressSink) Emit(event seam.StreamEvent) error {
	if event.EventType == seam.StreamToolProgress {
		select {
		case <-s.release:
		default:
			close(s.release)
		}
	}
	return s.hostTestSink.Emit(event)
}

func TestAwaitTurnStreamsHostProgressBeforeCompletionAndReply(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	release, invocation := make(chan struct{}), make(chan context.Context, 1)
	sink := &nativeProgressSink{release: release}
	host := hostTestDispatch(ctx, func(ctx context.Context, _ seam.ToolCall) (seam.ToolResult, error) {
		invocation <- ctx
		toolprogress.Report(ctx, "old")
		toolprogress.Report(ctx, "scanning")
		select {
		case <-release:
		case <-ctx.Done():
		}
		toolprogress.Report(ctx, "pending at completion")
		return seam.ToolResult{Content: seam.TextContent("ok")}, nil
	})
	defer host.close()
	adapter := New("binding", nil, hostTestLogger())
	notifs := make(chan InboundMessage, 2)
	replied := false
	notifs <- hostTestRequest("thread-1", "turn-1", "admitted", "fs", "{}", func(_ any, err error) {
		if err != nil || sink.events[len(sink.events)-1].EventType != seam.StreamToolCompleted {
			t.Fatalf("native reply preceded retained completion or failed: %v, %v", err, sink.events)
		}
		replied = true
		toolprogress.Report(context.WithoutCancel(<-invocation), "late")
		notifs <- InboundMessage{Method: notifyTurnCompleted, Params: json.RawMessage(
			`{"threadId":"thread-1","turnId":"turn-1","turn":{"id":"turn-1","status":"completed"}}`)}
	})
	req := seam.DispatchRequest{Command: seam.SendCommand{MessageID: "message-1"}}
	if _, err := adapter.awaitTurn(ctx, adapter.log, sink, req, host.session, notifs, host); err != nil || !replied {
		t.Fatalf("awaitTurn did not deliver the reply: %v", err)
	}
	want := []seam.StreamEventType{seam.StreamMessageStarted, seam.StreamToolStarted, seam.StreamToolProgress, seam.StreamToolCompleted, seam.StreamMessageCompleted}
	if len(sink.events) != len(want) {
		t.Fatalf("unexpected events: %#v", sink.events)
	}
	for i, event := range sink.events {
		if event.Sequence != int64(i) || event.EventType != want[i] {
			t.Fatalf("event %d has wrong order: %#v", i, event)
		}
		if i >= 1 && i <= 3 && event.ToolEvent.ToolCallID != "admitted" {
			t.Fatalf("event %d has wrong call ID: %#v", i, event)
		}
	}
	if got := sink.events[2]; got.ToolEvent.Note != "scanning" || got.Delta != nil {
		t.Fatalf("progress must only update the admitted tool row: %#v", got)
	}
}
