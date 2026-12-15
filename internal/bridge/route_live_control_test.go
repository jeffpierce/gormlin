package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// routeHistory stands in for the history owner with what the real one keeps:
// at most seam.LiveControlMaxHistory (128) receipts per read, each with the
// steer text it was given. 128 steers of 192 KiB are about 24 MiB, more than
// the route's 16 MiB reply bound, so the route has to trim to answer.
type routeHistory struct {
	seam.LiveWorkerControl
	asked chan int
}

const routeHistoryText = 192 << 10

func (h routeHistory) LiveControlHistory(_ context.Context, _ seam.LiveControlActor, query seam.LiveControlHistoryQuery) ([]seam.LiveControlReceipt, error) {
	h.asked <- query.Limit
	return historyReceipts(min(query.Limit, seam.LiveControlMaxHistory), routeHistoryText), nil
}

func historyReceipts(count, textBytes int) []seam.LiveControlReceipt {
	start := time.Date(2026, 12, 8, 7, 0, 0, 0, time.UTC)
	receipts := make([]seam.LiveControlReceipt, count)
	for i := range receipts {
		at := start.Add(time.Duration(i) * time.Second)
		receipts[i] = seam.LiveControlReceipt{
			OperationID: "operation", TraceID: "trace",
			ReceiptID: seam.OpaqueID(fmt.Sprintf("receipt-%03d", i)), CommandID: seam.OpaqueID(fmt.Sprintf("command-%03d", i)),
			Action: seam.LiveControlSteer, State: seam.LiveControlTerminal,
			Digest: strings.Repeat(fmt.Sprintf("%x", i%16), 64), Text: strings.Repeat("s", textBytes),
			Target: seam.LiveControlTarget{OperationID: "operation"}, CreatedAt: at, UpdatedAt: at, FinishedAt: at,
		}
	}
	return receipts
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

// The fixture and its teardown carry their own limits, so a run with
// -timeout=0 (no test deadline) still fails instead of hanging.
const (
	historyReplyLimit = 30 * time.Second
	historyCloseLimit = 10 * time.Second
)

func TestLiveControlHistoryRemainsBoundedAfterTrimming(t *testing.T) {
	// The lane worker logs after it posts, so the sink is shared with it.
	var logs syncBuffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	page := &boundedPage{posts: make(chan []byte, 1)}
	lanes := NewLanes(log)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), historyCloseLimit)
		defer cancel()
		_ = lanes.Close(ctx)
	})
	owner := routeHistory{asked: make(chan int, 1)}
	r := &Router{ch: page, log: log}
	deps := Deps{Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"}, Lanes: lanes, LiveControls: owner}
	raw, _ := json.Marshal(map[string]any{"operation_id": "operation", "limit": seam.LiveControlMaxHistory})
	r.routeLiveControl(Envelope{Kind: KindQuery, SchemaVersion: SchemaLiveControlHistory, CorrelationID: "large-count", Payload: raw}, deps, log)

	var reply []byte
	select {
	case reply = <-page.posts:
	case <-time.After(historyReplyLimit):
		t.Fatalf("live control route did not post its bounded reply within %s", historyReplyLimit)
	}
	select {
	case limit := <-owner.asked:
		if limit != seam.LiveControlMaxHistory {
			t.Fatalf("history owner was asked for %d rows, want %d", limit, seam.LiveControlMaxHistory)
		}
	default:
		t.Fatal("live control route replied without asking the history owner")
	}
	var response struct {
		Payload struct {
			Receipts     []seam.LiveControlReceipt `json:"receipts"`
			Truncated    bool                      `json:"truncated"`
			DroppedCount *int                      `json:"dropped_count"`
			Error        json.RawMessage           `json:"error"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(reply, &response); err != nil {
		t.Fatal(err)
	}
	got := response.Payload
	if len(reply) >= 16<<20 || !got.Truncated || got.DroppedCount == nil || *got.DroppedCount != 0 || len(got.Error) != 0 {
		t.Fatalf("history was not delivered as a bounded, visibly trimmed reply: size=%d truncated=%v dropped=%v error=%s",
			len(reply), got.Truncated, got.DroppedCount, got.Error)
	}
	if len(got.Receipts) != seam.LiveControlMaxHistory {
		t.Fatalf("trimming steer text dropped rows: kept %d of %d", len(got.Receipts), seam.LiveControlMaxHistory)
	}
	for i, receipt := range got.Receipts {
		if want := seam.OpaqueID(fmt.Sprintf("command-%03d", i)); receipt.CommandID != want || receipt.Text != "" || receipt.Digest == "" {
			t.Fatalf("receipt %d not kept in order as its audit fields: %+v", i, receipt)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), historyCloseLimit)
	defer cancel()
	if err := lanes.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if strings.Count(logs.String(), "cause=reply_too_large") != 1 || !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "truncated=true") {
		t.Fatalf("reply bound warning missing or repeated: %s", logs.String())
	}
}

// Dropping rows only happens past 16 MiB of trimmed receipts, which the route
// fixture can't reach with the 128 the owner keeps. This drives the drop
// branch directly with a reduced byte budget.
func TestLiveControlHistoryDropsRowsToFitByteBudget(t *testing.T) {
	all := historyReceipts(seam.LiveControlMaxHistory, 0)
	encoded := func(keep int) int {
		dropped := len(all) - keep
		raw, err := json.Marshal(liveControlReply{Receipts: receiptPrefix(all, keep), Truncated: true, DroppedCount: &dropped})
		if err != nil {
			t.Fatal(err)
		}
		return len(raw)
	}
	for _, keep := range []int{0, 1, 40, 127} {
		budget := encoded(keep)
		reply := liveControlReply{Receipts: &all, Truncated: true}
		raw, err := boundLiveControlReceipts(&reply, budget)
		if err != nil {
			t.Fatal(err)
		}
		kept := *reply.Receipts
		if len(raw) > budget || len(kept) != keep || *reply.DroppedCount != len(all)-keep {
			t.Fatalf("budget %d: kept %d dropped %d size %d, want kept %d dropped %d within budget",
				budget, len(kept), *reply.DroppedCount, len(raw), keep, len(all)-keep)
		}
		for i, receipt := range kept {
			if receipt.CommandID != all[i].CommandID {
				t.Fatalf("budget %d: row %d is %s, want the oldest rows first (%s)", budget, i, receipt.CommandID, all[i].CommandID)
			}
		}
		var view struct {
			Receipts     []json.RawMessage `json:"receipts"`
			DroppedCount int               `json:"dropped_count"`
		}
		if err := json.Unmarshal(raw, &view); err != nil || len(view.Receipts) != keep || view.DroppedCount != len(all)-keep {
			t.Fatalf("budget %d: encoded reply disagrees with the kept rows: err=%v rows=%d dropped=%d", budget, err, len(view.Receipts), view.DroppedCount)
		}
	}
}
