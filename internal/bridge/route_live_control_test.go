package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type oversizedHistory struct{ seam.LiveWorkerControl }

func (oversizedHistory) LiveControlHistory(context.Context, seam.LiveControlActor, seam.LiveControlHistoryQuery) ([]seam.LiveControlReceipt, error) {
	return []seam.LiveControlReceipt{{CommandID: "cmd", State: seam.LiveControlTerminal, Text: strings.Repeat("x", 17<<20)}}, nil
}

type failedHistory struct{ seam.LiveWorkerControl }

func (failedHistory) LiveControlHistory(context.Context, seam.LiveControlActor, seam.LiveControlHistoryQuery) ([]seam.LiveControlReceipt, error) {
	return nil, errors.New("review the saved control by its command id")
}

func TestOversizedLiveHistoryReturnsTrimmedRowsAndLogsCause(t *testing.T) {
	page := &startupPage{}
	lanes := NewLanes(nil)
	defer lanes.Close(context.Background())
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	r := &Router{ch: page, log: log}
	deps := Deps{Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"}, Lanes: lanes, LiveControls: oversizedHistory{}}
	raw, _ := json.Marshal(map[string]any{"operation_id": "operation", "limit": 128})
	r.routeLiveControl(Envelope{Kind: KindQuery, SchemaVersion: SchemaLiveControlHistory, CorrelationID: "large-history", Payload: raw}, deps, log)
	reply := waitReply(t, page, "large-history")
	receipts, ok := reply.Payload["receipts"].([]any)
	if !ok || len(receipts) != 1 {
		t.Fatalf("oversized history was refused instead of trimmed: %#v", reply.Payload)
	}
	receipt, _ := receipts[0].(map[string]any)
	if receipt["command_id"] != "cmd" || receipt["text"] != nil && receipt["text"] != "" {
		t.Fatalf("history receipt not reduced to its audit fields: %#v", receipt)
	}
	if reply.Payload["truncated"] != true || reply.Payload["dropped_count"] != float64(0) {
		t.Fatalf("trimmed history did not report its truncation and dropped count: %#v", reply.Payload)
	}
	if !strings.Contains(logs.String(), "cause=reply_too_large") || !strings.Contains(logs.String(), "truncated=true") {
		t.Fatalf("reply truncation cause missing from log: %s", logs.String())
	}
}

func TestLiveControlReplyShowsOnlyTheCause(t *testing.T) {
	page := &startupPage{}
	lanes := NewLanes(nil)
	defer lanes.Close(context.Background())
	log := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	r := &Router{ch: page, log: log}
	deps := Deps{Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"}, Lanes: lanes, LiveControls: failedHistory{}}
	raw, _ := json.Marshal(map[string]any{"operation_id": "operation", "limit": 20})
	r.routeLiveControl(Envelope{Kind: KindQuery, SchemaVersion: SchemaLiveControlHistory, CorrelationID: "failed-history", Payload: raw}, deps, log)
	reply := waitReply(t, page, "failed-history")
	failure, _ := reply.Payload["error"].(map[string]any)
	if failure["message"] != "review the saved control by its command id" {
		t.Fatalf("cause was wrapped or changed: %#v", failure)
	}
}

type manyHistory struct {
	seam.LiveWorkerControl
}

func (manyHistory) LiveControlHistory(context.Context, seam.LiveControlActor, seam.LiveControlHistoryQuery) ([]seam.LiveControlReceipt, error) {
	receipts := make([]seam.LiveControlReceipt, 120_000)
	id := strings.Repeat("x", 128)
	for i := range receipts {
		receipts[i].CommandID = seam.OpaqueID(id)
	}
	return receipts, nil
}

type boundedPage struct {
	posts chan []byte
}

func (p *boundedPage) PostToPage(_ seam.ModuleName, _ string, payload any) error {
	raw, err := json.Marshal(payload)
	if err == nil {
		p.posts <- raw
	}
	return err
}

func (*boundedPage) OnPageMessage(func(string, json.RawMessage)) {}

func TestLiveControlHistoryRemainsBoundedAfterTrimming(t *testing.T) {
	// The lane worker logs after it posts, so the sink is shared with it.
	var logs syncBuffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	page := &boundedPage{posts: make(chan []byte, 1)}
	lanes := NewLanes(log)
	defer lanes.Close(context.Background())
	r := &Router{ch: page, log: log}
	deps := Deps{Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"}, Lanes: lanes, LiveControls: manyHistory{}}
	raw, _ := json.Marshal(map[string]any{"operation_id": "operation", "limit": 128})
	r.routeLiveControl(Envelope{Kind: KindQuery, SchemaVersion: SchemaLiveControlHistory, CorrelationID: "large-count", Payload: raw}, deps, log)

	// The fake owner ignores the history limit the real one keeps (128), so
	// bounding 120,000 rows takes seconds of encoding, many times that under
	// -race. What this test checks is the reply's size and count, not how fast
	// it comes: it waits as long as the test run allows.
	var timeout <-chan time.Time
	if deadline, ok := t.Deadline(); ok {
		timeout = time.After(time.Until(deadline) - 5*time.Second)
	}
	select {
	case reply := <-page.posts:
		var response struct {
			Payload struct {
				Receipts     []json.RawMessage `json:"receipts"`
				Truncated    bool              `json:"truncated"`
				DroppedCount int               `json:"dropped_count"`
				Error        json.RawMessage   `json:"error"`
			} `json:"payload"`
		}
		if err := json.Unmarshal(reply, &response); err != nil {
			t.Fatal(err)
		}
		if len(reply) >= 16<<20 || !response.Payload.Truncated || response.Payload.DroppedCount == 0 ||
			len(response.Payload.Receipts) == 0 || len(response.Payload.Error) != 0 {
			t.Fatalf("history was not delivered as a bounded, visibly truncated reply: size=%d payload=%+v", len(reply), response.Payload)
		}
		if len(response.Payload.Receipts)+response.Payload.DroppedCount != 120_000 {
			t.Fatalf("truncation count does not account for the history rows: kept=%d dropped=%d", len(response.Payload.Receipts), response.Payload.DroppedCount)
		}
	case <-timeout:
		t.Fatal("live control route did not post its bounded reply before the test deadline")
	}
	if err := lanes.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "cause=reply_too_large") || !strings.Contains(logs.String(), "truncated=true") {
		t.Fatalf("reply bound warning missing: %s", logs.String())
	}
}
