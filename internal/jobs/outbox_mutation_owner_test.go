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

// A stale in-memory queue in a second Store must not overwrite a delivery
// that the first Store has already retained on the shared job.
func TestOutboxDeliveryRejectsStalePeerProjection(t *testing.T) {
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
	if _, err := peer.RecordJobResultDelivery(ctx, id, 0, seam.JobResultDelivery{State: seam.JobResultHeld, ReasonCode: "stale"}); err == nil {
		t.Fatal("stale peer delivery overwrote retained evidence")
	}
	rows, err := peer.PendingJobResults(ctx, 10)
	if err != nil || len(rows) != 1 || rows[0].ReasonCode != "first" || rows[0].Revision != 1 {
		t.Fatalf("peer pending list exposed stale result: %+v, %v", rows, err)
	}
	if _, err := peer.RecordJobResultDelivery(ctx, id, 0, seam.JobResultDelivery{State: seam.JobResultHeld, ReasonCode: "stale-after-refresh"}); err == nil {
		t.Fatal("delivery accepted an outdated expected revision")
	}
	current, err := peer.ReadJobResult(ctx, id)
	if err != nil || current.ReasonCode != "first" || current.Revision != 1 {
		t.Fatalf("peer exposed stale result: %+v, %v", current, err)
	}
	// Inspect the durable owner because the peer's cached row is stale.
	retained, err := peer.loadRetained(target)
	if err != nil || retained.Delivery == nil || retained.Delivery.ReasonCode != "first" || retained.Delivery.Revision != 1 {
		t.Fatalf("retained delivery changed: %+v, %v", retained.Delivery, err)
	}
}
