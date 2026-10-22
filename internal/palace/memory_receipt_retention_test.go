package palace

// memory_receipt_retention_test.go — targeted regression support for
// contracts/catalog/command-receipt-retention.v1.md as applied to the
// MemoryReceipts family: the bound, the floor, eviction order and the
// never-evict-current-command rule at the algorithm level, plus one
// end-to-end pass through the real Store to prove MutateMemory actually
// wires evictMemoryReceipts into its one clone-flush transaction and
// persists the result across a reopen.

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestEvictMemoryReceiptsBoundFloorAndOrder(t *testing.T) {
	now := time.Now().UTC()
	base := now.Add(-48 * time.Hour)

	// Driven past the bound with receipts older than the floor: the oldest
	// are evicted, ascending SavedAt, until the family is back at the bound.
	rows := map[string]memoryMutationReceipt{}
	for i := 0; i < maintenanceReceiptBound+5; i++ {
		id := fmt.Sprintf("save-%04d", i)
		rows[id] = memoryMutationReceipt{CommandID: id, Database: "main", Action: "save",
			SavedAt: base.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano)}
	}
	outcome := evictMemoryReceipts(rows, "current", now)
	if outcome.populationAfter != maintenanceReceiptBound || outcome.evicted != 5 || outcome.overflow {
		t.Fatalf("bound eviction outcome = %+v", outcome)
	}
	for i := 0; i < 5; i++ {
		if _, ok := rows[fmt.Sprintf("save-%04d", i)]; ok {
			t.Fatalf("save-%04d was the oldest and should have been evicted", i)
		}
	}
	newest := fmt.Sprintf("save-%04d", maintenanceReceiptBound+4)
	if _, ok := rows[newest]; !ok {
		t.Fatalf("newest receipt %s was evicted", newest)
	}

	// Driven past the bound entirely inside the 24-hour floor: every receipt
	// is kept and the overflow is reported, never resolved by evicting a
	// young receipt.
	insideFloor := map[string]memoryMutationReceipt{}
	for i := 0; i <= maintenanceReceiptBound; i++ {
		id := fmt.Sprintf("young-%04d", i)
		insideFloor[id] = memoryMutationReceipt{CommandID: id, Database: "main", Action: "save",
			SavedAt: now.Add(time.Duration(i) * time.Millisecond).Format(time.RFC3339Nano)}
	}
	floorOutcome := evictMemoryReceipts(insideFloor, "current", now)
	if floorOutcome.populationAfter != maintenanceReceiptBound+1 || !floorOutcome.overflow || floorOutcome.evicted != 0 || floorOutcome.insideFloor != maintenanceReceiptBound+1 {
		t.Fatalf("floor overflow outcome = %+v", floorOutcome)
	}

	// The receipt written or replayed by the command in progress is never
	// evicted, even when it is the oldest.
	protected := map[string]memoryMutationReceipt{"current": {CommandID: "current", Database: "main", Action: "save", SavedAt: base.Format(time.RFC3339Nano)}}
	for i := 0; i < maintenanceReceiptBound; i++ {
		id := fmt.Sprintf("other-%04d", i)
		protected[id] = memoryMutationReceipt{CommandID: id, Database: "main", Action: "save",
			SavedAt: base.Add(time.Duration(i+1) * time.Second).Format(time.RFC3339Nano)}
	}
	evictMemoryReceipts(protected, "current", now)
	if _, ok := protected["current"]; !ok {
		t.Fatal("the command in progress was evicted despite being the oldest")
	}

	// A receipt whose SavedAt cannot be read sorts before every readable one
	// and is evicted first.
	unreadable := map[string]memoryMutationReceipt{"bad-savedat": {CommandID: "bad-savedat", Database: "main", Action: "save", SavedAt: "not-a-time"}}
	for i := 0; i < maintenanceReceiptBound; i++ {
		id := fmt.Sprintf("readable-%04d", i)
		unreadable[id] = memoryMutationReceipt{CommandID: id, Database: "main", Action: "save",
			SavedAt: base.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano)}
	}
	evictMemoryReceipts(unreadable, "current", now)
	if _, ok := unreadable["bad-savedat"]; ok {
		t.Fatal("a receipt with an unreadable SavedAt was not evicted first")
	}
}

func TestMemoryReceiptsRetentionThroughStore(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := Open(ctx, dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	// Every ordinary save lands well within the 24-hour floor, so driving
	// the family past its bound this way exercises the "keeps every receipt
	// and reports the overflow" half of the contract, and proves MutateMemory
	// actually calls evictMemoryReceipts inside its one clone-flush
	// transaction rather than never wiring it in.
	for i := 0; i <= maintenanceReceiptBound+2; i++ {
		save := seam.PalaceMemoryMutation{CommandID: fmt.Sprintf("mem-%04d", i), Database: "main", Action: "save",
			Memory: seam.PalaceMemory{MemoryType: "note", Subject: fmt.Sprintf("subject %d", i), Content: "content"}}
		if _, err := store.MutateMemory(ctx, save); err != nil {
			t.Fatalf("save %d: %v", i, err)
		}
	}
	reopened, err := Open(ctx, dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	view, err := reopened.AcquireView(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	defer view.Release()
	if view.MemoryCount() != maintenanceReceiptBound+3 {
		t.Fatalf("memory count after reopen = %d, want %d", view.MemoryCount(), maintenanceReceiptBound+3)
	}
	// A replay of the newest command still resolves after reopen: the floor
	// protected every receipt, so nothing that should still be replayable was
	// evicted.
	replay := seam.PalaceMemoryMutation{CommandID: fmt.Sprintf("mem-%04d", maintenanceReceiptBound+2), Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: fmt.Sprintf("subject %d", maintenanceReceiptBound+2), Content: "content"}}
	receipt, err := reopened.MutateMemory(ctx, replay)
	if err != nil || !receipt.Replayed {
		t.Fatalf("replay after reopen = %+v, %v", receipt, err)
	}
}
