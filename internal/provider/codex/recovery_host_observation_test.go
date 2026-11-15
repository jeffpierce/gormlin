package codex

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
	"testing"
	"time"
)

// Synthetic only: these executors cannot run commands or touch native files.
func TestHostDispatchUncappedObservation(t *testing.T) {
	entered := make(chan bool, 140)
	release := make(chan struct{})
	h := hostTestDispatch(context.Background(), func(ctx context.Context, call seam.ToolCall) (seam.ToolResult, error) {
		_, deadline := ctx.Deadline()
		entered <- deadline
		select {
		case <-release:
		case <-ctx.Done():
			return seam.ToolResult{}, ctx.Err()
		}
		return seam.ToolResult{Content: seam.TextContent("synthetic")}, nil
	})
	defer h.close()
	sink, seq := &hostTestSink{}, int64(0)
	replies := 0
	for n := 0; n < 140; n++ {
		err := h.request(&Adapter{}, hostTestRequest("thread-1", "turn-1", fmt.Sprint(n), "fs", `{}`, func(_ any, err error) {
			if err != nil {
				t.Errorf("reply: %v", err)
			}
			replies++
		}), sink, &seq, "message")
		if err != nil {
			t.Fatalf("call %d: %v", n, err)
		}
	}
	for n := 0; n < 140; n++ {
		select {
		case deadline := <-entered:
			if deadline {
				t.Fatal("hidden execution deadline")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("concurrent calls were capped")
		}
	}
	close(release)
	for n := 0; n < 140; n++ {
		select {
		case done := <-h.done:
			if err := h.complete(&Adapter{}, done, sink, &seq, "message"); err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("completion lost")
		}
	}
	if replies != 140 || h.inFlight != 0 {
		t.Fatalf("replies=%d pending=%d", replies, h.inFlight)
	}
	q := newHostMCPIntentQueue()
	for n := 0; n < 140; n++ {
		if _, _, err := q.offer(hostMCPCall{callID: fmt.Sprint(n), tool: "fs", arguments: json.RawMessage(`{}`)}); err != nil {
			t.Fatal(err)
		}
	}
	if q.pendingCount() != 140 {
		t.Fatal("intent arrivals lost")
	}
}

func TestRecoveredMediaAndCommandObservation(t *testing.T) {
	spy := &codexMediaSpy{}
	emitter := turnEmitter{ctx: context.Background(), log: hostTestLogger(), session: &seam.ProviderSession{}, media: spy,
		binding: seam.BindingCoordinate{AccountID: "account", VendorModelID: "model"}}
	image, _ := json.Marshal(map[string]any{"type": "imageGeneration", "id": "image", "status": "completed", "result": base64.StdEncoding.EncodeToString([]byte("synthetic image bytes"))})
	failure := json.RawMessage(`{"type":"imageGeneration","id":"failure","status":"failed","failure":{"type":"usageLimitExceeded"}}`)
	command := json.RawMessage(`{"type":"commandExecution","id":"command","status":"completed","command":"synthetic only","cwd":"unused","exitCode":7,"aggregatedOutput":"failed output","durationMs":12}`)
	content, unsupported, err := projectRecoveryItems([]json.RawMessage{image, failure, command}, emitter)
	if err != nil || len(unsupported) != 0 {
		t.Fatalf("projection: %v %v", err, unsupported)
	}
	if len(content.Blocks) != 8 || len(spy.stored) != 1 {
		t.Fatalf("blocks=%d stored=%d", len(content.Blocks), len(spy.stored))
	}
	generated := content.Blocks[2]
	if generated.URI == "" || generated.Generated.AccountID != "account" {
		t.Fatal("generated image provenance lost")
	}
	failed := content.Blocks[5]
	if failed.Generated == nil || failed.Generated.Failure == nil || failed.Generated.Failure.Code != "usage_limit_exceeded" {
		t.Fatal("structured failure lost")
	}
	result := content.Blocks[7].ToolResult
	if !result.IsError || result.DurationMS == nil || *result.DurationMS != 12 {
		t.Fatal("nonzero command exit/duration not preserved")
	}
	_, unsupported, err = projectRecoveryItems([]json.RawMessage{image})
	if err != nil || len(unsupported) != 1 {
		t.Fatal("unretained image allowed complete adoption")
	}
}

type mediaRecoveryTransport struct {
	recoveryEvidenceTransport
	items []json.RawMessage
}

func (t *mediaRecoveryTransport) Do(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if method == "thread/items/list" {
		entries := make([]map[string]any, 0, len(t.items))
		for _, item := range t.items {
			entries = append(entries, map[string]any{"turnId": "turn", "item": item})
		}
		return json.Marshal(map[string]any{"data": entries, "nextCursor": nil})
	}
	return t.recoveryEvidenceTransport.Do(ctx, method, params)
}

func TestRecoveredMediaReaderObservation(t *testing.T) {
	image := json.RawMessage(`{"type":"imageGeneration","id":"image","status":"completed","result":"c3ludGhldGlj"}`)
	transport := &mediaRecoveryTransport{recoveryEvidenceTransport: recoveryEvidenceTransport{page: json.RawMessage(`{"data":[{"id":"turn","status":"completed","completedAt":1}]}`)}, items: []json.RawMessage{image}}
	spy := &codexMediaSpy{}
	emitter := turnEmitter{ctx: context.Background(), log: hostTestLogger(), session: &seam.ProviderSession{}, media: spy}
	result := readCompletedConnected(context.Background(), &RecoveryInspector{log: hostTestLogger()}, transport, seam.RecoveryObservation{ThreadID: "thread", TurnID: "turn"}, emitter)
	if !result.Complete || result.Response == nil || result.Response.Blocks[2].URI == "" {
		t.Fatalf("reader: %+v", result)
	}
	if len(result.Items) != 1 || string(result.Items[0]) != string(image) {
		t.Fatal("provider recovery evidence changed")
	}
	transport.page = json.RawMessage(`{"data":[{"id":"other-turn","status":"completed","completedAt":1}]}`)
	result = readCompletedConnected(context.Background(), &RecoveryInspector{log: hostTestLogger()}, transport, seam.RecoveryObservation{ThreadID: "thread", TurnID: "turn"}, emitter)
	if result.Complete || len(spy.stored) != 1 {
		t.Fatal("changed tip authorized media projection")
	}
}
