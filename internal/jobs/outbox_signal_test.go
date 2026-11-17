package jobs

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A job that ends with a parent waiting queues its result in process and tells the deliverer once, after the
// file is written; the deliverer reads the queue without scanning the other job files.
func TestSettledJobTellsTheDelivererItsResultIsQueued(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	target := seam.JobTarget{JobID: "settles", JobAttemptID: "attempt"}
	owner := seam.HostProcessIdentity{MachineID: "machine", PID: 7, CreationToken: "token"}
	at := time.Now().UTC()
	b := body{Record: seam.JobRecord{JobTarget: target, JobStartIntent: seam.JobStartIntent{Owner: owner}, ReceiptID: "receipt", State: seam.JobRunning, CreatedAt: at, UpdatedAt: at},
		Waiter: &seam.JobWaiter{JobWaiterTarget: seam.JobWaiterTarget{JobWaiterIdentity: seam.JobWaiterIdentity{JobTarget: target, WaiterID: "waiter"}},
			State: seam.JobWaiterTransferred, TransferCommandID: "transfer"}}
	if err := s.save(b); err != nil {
		t.Fatal(err)
	}
	var told atomic.Int32
	stop := s.ObserveQueuedResults(func() { told.Add(1) })
	if _, err := s.Settle(ctx, target, owner, seam.JobSettlement{Outcome: seam.JobInterrupted, ReasonCode: "interrupted"}); err != nil {
		t.Fatal(err)
	}
	if got := told.Load(); got != 1 {
		t.Fatalf("the deliverer was told %d times, want once", got)
	}
	rows, err := s.QueuedJobResults(ctx, 4)
	if err != nil || len(rows) != 1 || rows[0].Result.Source != target {
		t.Fatalf("queued results = %+v, %v; want the settled job's result", rows, err)
	}
	stop()
	other := seam.JobTarget{JobID: "settles-later", JobAttemptID: "attempt"}
	b.Record.JobTarget, b.Waiter.JobTarget = other, other
	if err := s.save(b); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Settle(ctx, other, owner, seam.JobSettlement{Outcome: seam.JobInterrupted, ReasonCode: "interrupted"}); err != nil {
		t.Fatal(err)
	}
	if got := told.Load(); got != 1 {
		t.Fatalf("a stopped observer was told again: %d", got)
	}
}
