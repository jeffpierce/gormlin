package message

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestInboxObserverCoalescesAtRealToolBoundary(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "controlled_wait", InputSchema: json.RawMessage(`{"type":"object"}`)}, func(ctx context.Context, _ tools.ToolCall) (string, error) {
		close(entered)
		select {
		case <-release:
			return "completed tool effect", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})
	var calls atomic.Int32
	var f *inboxObserverFixture
	f = newInboxObserver(t, registry, func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		call := calls.Add(1)
		if err := inboxObserverText(sink, "controlled provider output"); err != nil {
			return seam.DispatchOutcome{}, err
		}
		if call == 1 {
			return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, StopReason: seam.StopReasonToolUse, ToolCalls: []seam.ToolCall{{ID: "controlled-call", Name: "controlled_wait", Arguments: json.RawMessage(`{}`)}}}, nil
		}
		if call != 2 {
			t.Errorf("unexpected dispatch %d", call)
		}
		if req.WorkingTurns == nil {
			t.Error("no working transcript")
			return inboxObserverComplete(), nil
		}
		turn := req.WorkingTurns.Turns[len(req.WorkingTurns.Turns)-1]
		if turn.Role != seam.WorkingTurnUser || len(turn.ControlLinks) != 3 || len(turn.Content.Blocks) != 4 {
			t.Errorf("boundary batch: %+v", turn)
		}
		if len(turn.Content.Blocks) == 4 && (turn.Content.Blocks[0].Text != "correction one" || turn.Content.Blocks[1].Text != "correction two" || turn.Content.Blocks[2].Type != seam.ContentBlockImage || len(turn.Content.Blocks[2].Data) == 0 || turn.Content.Blocks[3].Text != "correction three") {
			t.Errorf("batch content/order/image hydration incorrect: %+v", turn)
		}
		if req.ReasoningEffort != "" || req.MaxTokens != 1024 || req.Binding.VendorModelID != testBinding().VendorModelID {
			t.Error("accepted settings changed during steering")
		}
		return inboxObserverComplete(), nil
	})
	accepted := f.start(t)
	awaitInboxSignal(t, entered)
	imageBytes, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aXcEAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	ref, err := f.objects.Put(context.Background(), imageBytes, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	f.submit(t, "correction-1", seam.TextContent("correction one"), false)
	second := seam.TextContent("correction two")
	second.Blocks = append(second.Blocks, seam.ContentBlock{Type: seam.ContentBlockImage, URI: f.objects.URI(ref), MediaType: ref.MediaType, Size: ref.Size, Filename: "controlled-pixel.png"})
	f.submit(t, "correction-2", second, false)
	f.submit(t, "correction-3", seam.TextContent("correction three"), false)
	items, err := f.store.ListInbox(context.Background(), f.coord)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.State != "pending" {
			t.Errorf("queue ack claimed delivery: %+v", item)
		}
	}
	close(release)
	waitTerminal(t, f.done)
	items, err = f.store.ListInbox(context.Background(), f.coord)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.State != "delivered" || item.OperationID != accepted.OperationID || item.Boundary != "tool_round" {
			t.Errorf("final delivery: %+v", item)
		}
	}
	transcript, err := f.store.LoadTranscript(context.Background(), f.coord.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if len(transcript.Entries) != 1 || transcript.Entries[0].WorkingTurns == nil {
		t.Fatalf("durable working transcript missing: %+v", transcript)
	}
	t.Logf("operation=%s pending_items=3 delivered_items=%d boundary=tool_round provider_dispatches=%d immutable_model=%s immutable_effort=none_advertised image_bytes_retained=%d", accepted.OperationID, len(items), calls.Load(), testBinding().VendorModelID, ref.Size)
}

func TestInboxObserverHumanInputEpochAdvancesOnlyWhenDelivered(t *testing.T) {
	entered, sampleQueued, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	observed := make(chan seam.OpaqueID, 3)
	var toolCalls atomic.Int32
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "observe_human_input", InputSchema: json.RawMessage(`{"type":"object"}`)}, func(ctx context.Context, _ tools.ToolCall) (string, error) {
		observed <- tools.ExecutionContextFrom(ctx).LatestHumanInput()
		if toolCalls.Add(1) == 1 {
			close(entered)
			select {
			case <-sampleQueued:
				observed <- tools.ExecutionContextFrom(ctx).LatestHumanInput()
			case <-release:
				return "observed", nil
			}
			<-release
		}
		return "observed", nil
	})
	var dispatches atomic.Int32
	f := newInboxObserver(t, registry, func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		switch dispatches.Add(1) {
		case 1, 2:
			return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, StopReason: seam.StopReasonToolUse,
				ToolCalls: []seam.ToolCall{{ID: "epoch-tool", Name: "observe_human_input", Arguments: json.RawMessage(`{}`)}}}, nil
		case 3:
			return inboxObserverComplete(), nil
		default:
			t.Errorf("unexpected provider dispatch %d", dispatches.Load())
			return inboxObserverComplete(), nil
		}
	})
	accepted := f.start(t)
	awaitInboxSignal(t, entered)
	item := f.submit(t, "human-continuation", seam.TextContent("continue"), false)
	first := <-observed
	close(sampleQueued)
	queued := <-observed
	close(release)
	waitTerminal(t, f.done)
	second := <-observed
	if first != accepted.MessageID {
		t.Errorf("initial human epoch=%q, want accepted message %q", first, accepted.MessageID)
	}
	if queued != accepted.MessageID {
		t.Errorf("queued inbox prematurely advanced human epoch=%q, want %q", queued, accepted.MessageID)
	}
	if second != item.ItemID {
		t.Errorf("continued human epoch=%q, want delivered inbox item %q", second, item.ItemID)
	}
	items, err := f.store.ListInbox(context.Background(), f.coord)
	if err != nil || len(items) != 1 || items[0].State != "delivered" {
		t.Fatalf("inbox delivery=%+v err=%v", items, err)
	}
	t.Logf("operation=%s first_tool_epoch=%s queued_tool_epoch=%s continued_tool_epoch=%s inbox_state=%s provider_dispatches=%d", accepted.OperationID, first, queued, second, items[0].State, dispatches.Load())
}
