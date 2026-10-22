package message

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestInboxObserverGracefulControlUsesUncappedSharedInbox(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "control_wait", InputSchema: json.RawMessage(`{"type":"object"}`)}, func(ctx context.Context, _ tools.ToolCall) (string, error) {
		close(entered)
		select {
		case <-release:
			return "completed", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})
	var calls atomic.Int32
	f := newInboxObserver(t, registry, func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
		if calls.Add(1) == 1 {
			return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, StopReason: seam.StopReasonToolUse, ToolCalls: []seam.ToolCall{{ID: "control-boundary", Name: "control_wait", Arguments: json.RawMessage(`{}`)}}}, nil
		}
		turn := req.WorkingTurns.Turns[len(req.WorkingTurns.Turns)-1]
		if len(turn.ControlLinks) != 12 || len(turn.Content.Blocks[0].Text) != 70*1024 {
			t.Errorf("shared batch links=%d first_text_bytes=%d", len(turn.ControlLinks), len(turn.Content.Blocks[0].Text))
		}
		return inboxObserverComplete(), nil
	})
	accepted := f.start(t)
	awaitInboxSignal(t, entered)
	actor := seam.LiveControlActor{PrincipalID: f.coord.Endpoint.PrincipalID, Endpoint: &f.coord.Endpoint}
	ctx := context.Background()
	for i := 0; i < 12; i++ {
		text := fmt.Sprintf("control correction %d", i)
		if i == 0 {
			text = strings.Repeat("x", 70*1024)
		}
		command, err := f.a.ControlLive(ctx, seam.LiveControlBegin{CommandID: seam.OpaqueID(fmt.Sprintf("control-%d", i)), Action: seam.LiveControlSteer, Mode: "graceful", Actor: actor, Target: seam.LiveControlTarget{OperationID: accepted.OperationID, ControlGeneration: 999999, Conversation: seam.ConversationCoordinate{HeadID: "stale-head", Generation: 999999}}, Text: text})
		if err != nil || command.State != seam.LiveControlQueued {
			t.Fatalf("control %d: %+v %v", i, command, err)
		}
		if command.Result.RequestHandedOff {
			t.Fatal("queued ack falsely reported model delivery")
		}
	}
	close(release)
	waitTerminal(t, f.done)
	for i := 0; i < 12; i++ {
		command, err := f.a.ReadLiveControl(ctx, actor, seam.OpaqueID(fmt.Sprintf("control-%d", i)))
		if err != nil || command.State != seam.LiveControlDelivered || !command.Result.RequestHandedOff || command.Result.SteerDelivery.Boundary != "tool_round" {
			t.Fatalf("control receipt %d: %+v %v", i, command, err)
		}
	}
	t.Logf("operation=%s queued_controls=12 text_bytes=71680 stale_generation_ignored=true boundary=tool_round all_receipts_delivered=true provider_dispatches=%d", accepted.OperationID, calls.Load())
}

func TestInboxObserverPreflightFailureRetainedWithoutReplay(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "preflight_wait", InputSchema: json.RawMessage(`{"type":"object"}`)}, func(ctx context.Context, _ tools.ToolCall) (string, error) {
		close(entered)
		select {
		case <-release:
			return "completed", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})
	var calls atomic.Int32
	f := newInboxObserver(t, registry, func(context.Context, seam.DispatchRequest, seam.StreamSink) (seam.DispatchOutcome, error) {
		calls.Add(1)
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, StopReason: seam.StopReasonToolUse, ToolCalls: []seam.ToolCall{{ID: "preflight-boundary", Name: "preflight_wait", Arguments: json.RawMessage(`{}`)}}}, nil
	})
	accepted := f.start(t)
	awaitInboxSignal(t, entered)
	content := seam.TextContent("retain correction after missing image")
	ref := objects.Ref{Digest: strings.Repeat("0", 64), MediaType: "image/png", Size: 68}
	content.Blocks = append(content.Blocks, seam.ContentBlock{Type: seam.ContentBlockImage, URI: f.objects.URI(ref), MediaType: ref.MediaType, Size: ref.Size})
	f.submit(t, "missing-image-correction", content, false)
	close(release)
	waitTerminal(t, f.done)
	ctx := context.Background()
	items, err := f.store.ListInbox(ctx, f.coord)
	if err != nil || len(items) != 1 || items[0].State != "failed" {
		t.Fatalf("failed input not retained: %+v %v", items, err)
	}
	f.a.ResumeInbox(f.coord)
	f.a.mu.Lock()
	pumping := f.a.inboxPumps[f.coord.ConversationID]
	f.a.mu.Unlock()
	if calls.Load() != 1 {
		t.Fatalf("failed preflight replayed provider: %d", calls.Load())
	}
	removed, err := f.store.EditInbox(ctx, seam.InboxMutation{AttachmentCoordinate: f.coord, ItemID: items[0].ItemID, ExpectedRevision: items[0].Revision}, true)
	if err != nil || removed.State != "removed" || removed.Cause == "" || len(removed.Content.Blocks) != 2 {
		t.Fatalf("dismiss lost failure evidence: %+v %v", removed, err)
	}
	t.Logf("operation=%s failed_correction_retained=true missing_image_preflight=true provider_dispatches=%d automatic_retry=false dismissed_history_retained=true background_pump=%v", accepted.OperationID, calls.Load(), pumping)
}
