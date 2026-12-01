package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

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
