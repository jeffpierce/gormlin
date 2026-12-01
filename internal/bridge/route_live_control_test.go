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
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	page := &boundedPage{posts: make(chan []byte, 1)}
	lanes := NewLanes(log)
	defer lanes.Close(context.Background())
	r := &Router{ch: page, log: log}
	deps := Deps{Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"}, Lanes: lanes, LiveControls: manyHistory{}}
	raw, _ := json.Marshal(map[string]any{"operation_id": "operation", "limit": 128})
	r.routeLiveControl(Envelope{Kind: KindQuery, SchemaVersion: SchemaLiveControlHistory, CorrelationID: "large-count", Payload: raw}, deps, log)

	select {
	case reply := <-page.posts:
		if len(reply) >= 16<<20 || !bytes.Contains(reply, []byte(seam.CodeProtocolUnqualified)) ||
			!bytes.Contains(reply, []byte("reply exceeds its read limit")) {
			t.Fatalf("trimmed history remained oversized or lacked the bounded error: size=%d", len(reply))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("live control route did not post its bounded reply")
	}
	if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "cause=reply_too_large") || !strings.Contains(logs.String(), "truncated=true") {
		t.Fatalf("reply bound warning missing: %s", logs.String())
	}
}
