package jobs

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A second Store whose in-memory queue is behind the retained delivery (stale revision, stale row) does not
// get refused: it records against the retained record, the revision keeps growing, and the retained
// evidence of the first delivery is extended, never lost.
func TestOutboxDeliveryFromStaleProjectionRecordsLatest(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	a, peer := NewStore(h, log), NewStore(h, log)
	target := seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}
	at := time.Now().UTC()
	result := seam.JobTerminalResult{Source: target, SourceReceiptID: "receipt", WaiterID: "waiter"}
	id := resultIdentity(result)
	row := seam.JobResultOutboxRecord{ResultID: id, Result: result, State: seam.JobResultPending, CreatedAt: at, UpdatedAt: at}
	b := body{Record: seam.JobRecord{JobTarget: target, ReceiptID: "receipt", State: seam.JobTerminal, Outcome: seam.JobInterrupted, ReasonCode: "interrupted", CreatedAt: at, UpdatedAt: at}, Delivery: &row}
	a.mu.Lock()
	err = a.save(b)
	a.unlockMutation(func() {})
	if err != nil {
		t.Fatal(err)
	}
	one, two := row, row
	a.outbox[id], peer.outbox[id] = &one, &two
	a.outboxByJob[target], peer.outboxByJob[target] = id, id
	if _, err := a.RecordJobResultDelivery(ctx, id, 0, seam.JobResultDelivery{State: seam.JobResultHeld, ReasonCode: "first"}); err != nil {
		t.Fatal(err)
	}
	second, err := peer.RecordJobResultDelivery(ctx, id, 0, seam.JobResultDelivery{State: seam.JobResultHeld, ReasonCode: "second"})
	if err != nil {
		t.Fatalf("stale peer delivery was refused: %v", err)
	}
	if second.Revision != 2 || second.ReasonCode != "second" {
		t.Fatalf("stale peer delivery did not extend the retained record: %+v", second)
	}
	retained, err := peer.loadRetained(target)
	if err != nil || retained.Delivery == nil || retained.Delivery.ReasonCode != "second" || retained.Delivery.Revision != 2 {
		t.Fatalf("retained delivery: %+v, %v", retained.Delivery, err)
	}
}
