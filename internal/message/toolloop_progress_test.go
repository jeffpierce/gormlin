package message

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolprogress"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type progressTestSink struct {
	*fakeSink
	progress func()
}

func (s progressTestSink) Emit(event seam.StreamEvent) error {
	err := s.fakeSink.Emit(event)
	if event.EventType == seam.StreamToolProgress {
		s.progress()
	}
	return err
}

func TestRunToolLoopProgressStopsWithCall(t *testing.T) {
	ctx, cancel := context.WithTimeout(fullTierCtx(), 5*time.Second)
	defer cancel()
	release := make(chan struct{})
	releaseHandler := sync.OnceFunc(func() { close(release) })
	defer releaseHandler()
	handlerDone := make(chan struct{})
	reg := tools.NewRegistry()
	reg.Register(tools.ToolDefinition{Name: "probe"}, func(ctx context.Context, _ tools.ToolCall) (string, error) {
		defer close(handlerDone)
		toolprogress.Report(ctx, "first")
		toolprogress.Report(ctx, "latest")
		<-release // Deliberately ignore Stop, like a handler stuck in a read.
		toolprogress.Report(context.WithoutCancel(ctx), "late")
		return "", nil
	})

	down, wrapped := newTestSink()
	wrapped.down = progressTestSink{down, cancel}
	_, parts, err := RunToolLoop(ctx, ToolLoopParams{Sink: wrapped, Registry: reg}, ToolLoopOutcome{
		StopReason: StopReasonToolUse,
		ToolCalls:  []tools.ToolCall{{ID: "admitted", Name: "probe", IDSource: seam.ToolCallIDHost}},
	})
	if typed, ok := err.(seam.TypedError); !ok || typed.Code != seam.CodeCancelled {
		t.Fatalf("Stop did not release the blocked handler: %v", err)
	}
	if len(parts) != 2 || parts[1].ToolResult == nil || !parts[1].ToolResult.IsError {
		t.Fatalf("missing canonical cancelled result: %#v", parts)
	}
	select {
	case <-handlerDone:
		t.Fatal("test handler finished before the host released it")
	default:
	}
	releaseHandler()
	select {
	case <-handlerDone:
	case <-time.After(time.Second):
		t.Fatal("late handler did not finish")
	}

	_, events, _, _ := down.snapshot()
	want := []seam.StreamEventType{seam.StreamToolStarted, seam.StreamToolProgress, seam.StreamToolCompleted}
	if len(events) != len(want) {
		t.Fatalf("unexpected events: %#v", events)
	}
	for i, event := range events {
		if event.Sequence != int64(i) || event.EventType != want[i] || event.ToolEvent.ToolCallID != "admitted" || event.ProviderItemID != nil {
			t.Fatalf("event %d has wrong order or identity: %#v", i, event)
		}
	}
	if got := events[1].ToolEvent.Note; got != "latest" || events[1].Delta != nil {
		t.Fatalf("progress must only update the admitted tool row: %#v", events[1])
	}
}

func TestNativeHostControlForwardsProgressToRegistry(t *testing.T) {
	ctx := fullTierCtx()
	var mailbox toolprogress.Mailbox
	reg := tools.NewRegistry()
	reg.Register(tools.ToolDefinition{Name: "probe"}, func(ctx context.Context, _ tools.ToolCall) (string, error) {
		toolprogress.Report(ctx, "registry handler")
		return "ok", nil
	})
	host := hostToolsControl(ctx, reg, nil, func(context.Context) bool { return true }, nil, []seam.ToolDefinition{{Name: "probe"}}, "", "")
	result, err := host.Execute(toolprogress.Bind(context.Background(), &mailbox), seam.ToolCall{ID: "native-call", Name: "probe"})
	if err != nil || result.IsError || result.ToolCallID != "native-call" || mailbox.Take(ctx, time.Now()) != "registry handler" {
		t.Fatalf("native registry did not receive the invocation mailbox: result=%v err=%v", result, err)
	}
}
