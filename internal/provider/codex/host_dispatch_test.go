package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type hostTestSink struct {
	events []seam.StreamEvent
}

func (s *hostTestSink) Emit(ev seam.StreamEvent) error {
	s.events = append(s.events, ev)
	return nil
}

func hostTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func hostTestRequest(thread, turn, call, tool string, args string, reply func(any, error)) InboundMessage {
	p := hostCallParams{ThreadID: thread, TurnID: turn, CallID: call, Namespace: hostToolNamespace, Tool: tool, Arguments: json.RawMessage(args)}
	raw, _ := json.Marshal(p)
	return InboundMessage{Method: "item/tool/call", Params: raw, Request: true, Reply: reply}
}

func hostTestDispatch(ctx context.Context, execute func(context.Context, seam.ToolCall) (seam.ToolResult, error)) *hostDispatch {
	return newHostDispatch(ctx, seam.DispatchRequest{HostTools: &seam.HostToolControl{
		Definitions: []seam.ToolDefinition{{Name: "fs"}}, Execute: execute,
	}}, &seam.ProviderSession{ProviderSessionID: "thread-1", ProviderTurnID: "turn-1"}, hostTestLogger())
}

func TestHostDispatchObservesDeadlineWhenExecutorReturnsErrorResult(t *testing.T) {
	dispatchCtx := context.Background()
	callCtx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	result := seam.ToolResult{Content: seam.TextContent("MCP call failed: cancelled"), IsError: true}
	done := hostCallDone{result: result}
	if cause := observedHostCallCause(done, dispatchCtx, callCtx, true); cause != "host_deadline_exceeded" {
		t.Fatalf("deadline was not observed for canonical error result: %q", cause)
	}
	if !reflect.DeepEqual(done.result, result) {
		t.Fatal("deadline observation replaced the executor's canonical result")
	}
	success := hostCallDone{result: seam.ToolResult{Content: seam.TextContent("completed")}}
	if cause := observedHostCallCause(success, dispatchCtx, callCtx, true); cause != "" {
		t.Fatalf("deadline race rewrote a successful result: %q", cause)
	}
	remoteError := done
	remoteError.result.OriginalResult = &seam.ToolResultArtifactRef{URI: "gormlin-objects://sha256/retained"}
	if cause := observedHostCallCause(remoteError, dispatchCtx, callCtx, true); cause != "" {
		t.Fatalf("deadline race attributed a complete remote error to the host: %q", cause)
	}
}

func TestHostDispatchDuplicateIdentityRunsOnceAndReplays(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var calls atomic.Int32
	h := hostTestDispatch(ctx, func(context.Context, seam.ToolCall) (seam.ToolResult, error) {
		calls.Add(1)
		return seam.ToolResult{Content: seam.TextContent("one")}, nil
	})
	a := &Adapter{log: hostTestLogger()}
	sink := &hostTestSink{}
	var first, second any
	var firstErr, secondErr error
	if err := h.request(a, hostTestRequest("thread-1", "turn-1", "call-1", "fs", `{"path":"a"}`, func(v any, err error) { first, firstErr = v, err }), sink, new(int64), "message-1"); err != nil {
		t.Fatal(err)
	}
	if err := h.request(a, hostTestRequest("thread-1", "turn-1", "call-1", "fs", `{"path":"a"}`, func(v any, err error) { second, secondErr = v, err }), sink, new(int64), "message-1"); err != nil {
		t.Fatal(err)
	}
	done := <-h.done
	if err := h.complete(a, done, sink, new(int64), "message-1"); err != nil {
		t.Fatal(err)
	}
	if firstErr != nil || secondErr != nil || first == nil || second == nil || !reflect.DeepEqual(first, second) {
		t.Fatalf("duplicate waiters did not receive one response: first=%#v/%v second=%#v/%v", first, firstErr, second, secondErr)
	}
	var replay any
	if err := h.request(a, hostTestRequest("thread-1", "turn-1", "call-1", "fs", `{"path":"a"}`, func(v any, err error) {
		replay = v
		if err != nil {
			t.Errorf("replay error: %v", err)
		}
	}), sink, new(int64), "message-1"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, replay) || calls.Load() != 1 {
		t.Fatalf("replay changed effect or response: calls=%d first=%#v replay=%#v", calls.Load(), first, replay)
	}
	var changedErr error
	if err := h.request(a, hostTestRequest("thread-1", "turn-1", "call-1", "fs", `{"path":"b"}`, func(_ any, err error) { changedErr = err }), sink, new(int64), "message-1"); err == nil || changedErr == nil || calls.Load() != 1 {
		t.Fatalf("changed duplicate was not refused: request=%v reply=%v calls=%d", err, changedErr, calls.Load())
	}
	var wrongErr error
	if err := h.request(a, hostTestRequest("other-thread", "turn-1", "call-2", "fs", `{}`, func(_ any, err error) { wrongErr = err }), sink, new(int64), "message-1"); err == nil || wrongErr == nil || calls.Load() != 1 {
		t.Fatalf("wrong-thread call had an effect: request=%v reply=%v calls=%d", err, wrongErr, calls.Load())
	}
}

func TestHostDispatchDuplicateRequiresReply(t *testing.T) {
	h := hostTestDispatch(context.Background(), func(context.Context, seam.ToolCall) (seam.ToolResult, error) {
		return seam.ToolResult{}, errors.New("should not run")
	})
	msg := hostTestRequest("thread-1", "turn-1", "call-1", "fs", `{}`, nil)
	if got := h.request(&Adapter{log: hostTestLogger()}, msg, &hostTestSink{}, new(int64), "message-1"); got == nil {
		t.Fatalf("missing reply was not refused: %v", got)
	}
}

func TestHostDispatchRetainsCanonicalImageBeforeHydratingNativeReply(t *testing.T) {
	transient := testImageBlock([]byte("host capture"))
	canonical := transient
	canonical.Data = nil
	sink := &hostTestSink{}
	control := &seam.HostToolControl{
		Definitions: []seam.ToolDefinition{{Name: "browser"}},
		Execute: func(context.Context, seam.ToolCall) (seam.ToolResult, error) {
			return seam.ToolResult{Content: seam.Content{Blocks: []seam.ContentBlock{canonical}}}, nil
		},
		HydrateImages: func(context.Context, seam.ToolResult) (seam.ToolResult, error) {
			if len(sink.events) == 0 || sink.events[len(sink.events)-1].EventType != seam.StreamToolCompleted {
				t.Fatal("provider image hydration ran before canonical tool completion was retained")
			}
			return seam.ToolResult{Content: seam.Content{Blocks: []seam.ContentBlock{transient}}}, nil
		},
	}
	h := newHostDispatch(context.Background(), seam.DispatchRequest{HostTools: control},
		&seam.ProviderSession{ProviderSessionID: "thread-1", ProviderTurnID: "turn-1"}, hostTestLogger())
	a := &Adapter{log: hostTestLogger()}
	var reply any
	if err := h.request(a, hostTestRequest("thread-1", "turn-1", "image-call", "browser", `{}`, func(value any, err error) {
		if err != nil {
			t.Errorf("native reply: %v", err)
		}
		reply = value
	}), sink, new(int64), "message-1"); err != nil {
		t.Fatal(err)
	}
	if err := h.complete(a, <-h.done, sink, new(int64), "message-1"); err != nil {
		t.Fatal(err)
	}
	completed := sink.events[len(sink.events)-1].ToolEvent.Result.Content.Blocks[0]
	if completed.URI != canonical.URI || len(completed.Data) != 0 {
		t.Fatal("canonical tool event was replaced with provider-facing image bytes")
	}
	encoded, err := json.Marshal(reply)
	if err != nil || !bytes.Contains(encoded, []byte("data:image/png;base64,")) || !bytes.Contains(encoded, []byte("inputImage")) {
		t.Fatalf("native provider reply omitted image bytes: %s (%v)", encoded, err)
	}
}

func TestHostDispatchDoesNotHydrateTextOnlyCancelledResult(t *testing.T) {
	result := seam.ToolResult{Content: seam.TextContent("MCP call failed: cancelled"), IsError: true}
	hydrationCalled := false
	control := &seam.HostToolControl{
		Definitions: []seam.ToolDefinition{{Name: "browser"}},
		Execute:     func(context.Context, seam.ToolCall) (seam.ToolResult, error) { return result, nil },
		HydrateImages: func(context.Context, seam.ToolResult) (seam.ToolResult, error) {
			hydrationCalled = true
			return seam.ToolResult{}, context.Canceled
		},
	}
	h := newHostDispatch(context.Background(), seam.DispatchRequest{HostTools: control},
		&seam.ProviderSession{ProviderSessionID: "thread-1", ProviderTurnID: "turn-1"}, hostTestLogger())
	sink := &hostTestSink{}
	a := &Adapter{log: hostTestLogger()}
	if err := h.request(a, hostTestRequest("thread-1", "turn-1", "cancelled-call", "browser", `{}`, func(_ any, err error) {
		if err != nil {
			t.Errorf("native reply: %v", err)
		}
	}), sink, new(int64), "message-1"); err != nil {
		t.Fatal(err)
	}
	if err := h.complete(a, <-h.done, sink, new(int64), "message-1"); err != nil {
		t.Fatal(err)
	}
	completion := h.calls["cancelled-call"].response
	if hydrationCalled || completion.providerError != nil || completion.canonical.IsError != result.IsError ||
		completion.provider.IsError != result.IsError || completion.canonical.Content.Blocks[0].Text != result.Content.Blocks[0].Text ||
		completion.provider.Content.Blocks[0].Text != result.Content.Blocks[0].Text {
		t.Fatalf("text result was altered by unnecessary hydration: called=%v completion=%#v", hydrationCalled, completion)
	}
}
