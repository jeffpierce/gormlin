package message

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"io"
	"log/slog"
	"strings"
	"testing"
)

type repairDenyObjectRead struct{ t *testing.T }

func (d repairDenyObjectRead) Read(context.Context, objects.Ref) ([]byte, error) {
	d.t.Fatal("denied object/file effect reached")
	return nil, nil
}

func TestRepairHistoricalImageTextProjectionNeverReads(t *testing.T) {
	image := seam.ContentBlock{Type: seam.ContentBlockImage, URI: "unavailable-object", MediaType: "image/png", Size: 42}
	result := seam.ToolResult{ToolCallID: "call", Content: seam.Content{Blocks: []seam.ContentBlock{image}}}
	original := seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult, ToolResult: &result}}}
	h := imageHydrator{ctx: context.Background(), reader: repairDenyObjectRead{t}, delivery: imageDelivery{}}
	request := seam.DispatchRequest{History: seam.Transcript{Entries: []seam.TranscriptEntry{{Response: &original}}}, Command: seam.SendCommand{Input: seam.TextContent("text-only request")}}
	got, err := h.request(request)
	if err != nil {
		t.Fatal(err)
	}
	projected := got.History.Entries[0].Response.Blocks[0].ToolResult.Content.Blocks[0]
	if projected.Type != seam.ContentBlockText || projected.Text == "" || original.Blocks[0].ToolResult.Content.Blocks[0].Type != seam.ContentBlockImage {
		t.Fatal("metadata projection or detached history failed")
	}
	t.Logf("text-only projection=%q object reads=0 canonical history unchanged", projected.Text)
}

func TestRepairCompletionMeasuresExactPersistedEnvelope(t *testing.T) {
	call := tools.ToolCall{ID: "call", Name: "synthetic", IDSource: seam.ToolCallIDProvider}
	for _, kind := range []string{"large_error", "envelope_edge", "invalid_json", "small"} {
		t.Run(kind, func(t *testing.T) {
			down, sink := newTestSink()
			result := tools.ToolResult{ToolCallID: call.ID, Content: "ok"}
			switch kind {
			case "large_error":
				result.Content, result.IsError = strings.Repeat("x", 3<<20), true
			case "envelope_edge":
				result.Content = strings.Repeat("x", seam.MaxJournalPayload/2)
				raw, _ := json.Marshal(sink.stamp(toolCompletedEvent(0, "message", call, result)))
				result.Content = result.Content[:len(result.Content)-(len(raw)-seam.MaxJournalPayload)/2+16]
			case "invalid_json":
				result.Canonical = &seam.ToolResult{Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Data: json.RawMessage(`{`)}}}}
			}
			got, event, replaced := prepareToolCompleted(sink, "message", call, result)
			raw, err := json.Marshal(event)
			if err != nil || len(raw) > seam.MaxJournalPayload || replaced != (kind != "small") {
				t.Fatalf("replacement=%t bytes=%d err=%v", replaced, len(raw), err)
			}
			if err := sink.emitPrepared(event); err != nil {
				t.Fatal(err)
			}
			retained, err := json.Marshal(down.stream[0])
			if err != nil || string(raw) != string(retained) {
				t.Fatal("retained frame differs from measured frame")
			}
			if got.Content != event.Delta.Blocks[0].ToolResult.Content.Blocks[0].Text {
				t.Fatal("continuation and retained result diverged")
			}
			t.Logf("case=%s exact retained bytes=%d replacement=%t", kind, len(raw), replaced)
		})
	}
}

// Only a synthetic in-memory handler is registered; redispatch is an assertion,
// not a provider. There is no file handler, upload store or network transport.
func TestRepairOversizeToolErrorContinuesWithRetainedResult(t *testing.T) {
	down, sink := newTestSink()
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "synthetic", InputSchema: json.RawMessage(`{"type":"object"}`)}, func(context.Context, tools.ToolCall) (string, error) {
		return "", errors.New(strings.Repeat("x", 3<<20))
	})
	continued := false
	_, parts, err := RunToolLoop(fullTierCtx(), ToolLoopParams{Sink: sink, Registry: registry, MessageID: "message", Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Redispatch: func(_ context.Context, parts []seam.ContentBlock) (ToolLoopOutcome, error) {
		continued = true
		if len(parts) != 2 || !parts[1].ToolResult.IsError || !strings.Contains(parts[1].ToolResult.Content.Blocks[0].Text, "8388608") {
			t.Fatal("bounded error missing from continuation")
		}
		return ToolLoopOutcome{StopReason: StopReasonEndTurn}, nil
	}}, ToolLoopOutcome{StopReason: StopReasonToolUse, ToolCalls: []tools.ToolCall{{ID: "call", Name: "synthetic", Arguments: json.RawMessage(`{}`)}}})
	if err != nil || !continued || len(parts) != 2 {
		t.Fatalf("continuation=%t parts=%d err=%v", continued, len(parts), err)
	}
	for _, event := range down.stream {
		raw, err := json.Marshal(event)
		if err != nil || len(raw) > seam.MaxJournalPayload {
			t.Fatal("unretained oversized event")
		}
	}
	t.Log("synthetic handler -> exact bounded completion -> canonical parts -> redispatch completed; no external effects")
}
