package jobs

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestArchivedForegroundCaller(t *testing.T) {
	r := newArchiveRig(t)
	b := owedFixture()
	b.Waiter.TransferCommandID = ""
	b.Waiter.TransferReceiptID = ""
	b.Delivery = nil
	if err := r.s.save(b); err != nil {
		t.Fatal(err)
	}
	if err := r.h.Jobs.Archive("job"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	id := b.Waiter.JobWaiterIdentity
	if w, err := r.s.ReadWaiter(ctx, id); err != nil || w.State != seam.JobWaiterTerminal {
		t.Errorf("waiter %v %v", w.State, err)
	}
	actor := seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "p", HostID: "h"}}
	move, err := r.s.TransferWaiter(ctx, seam.JobDetachCommand{Target: b.Waiter.JobWaiterTarget, CommandID: "late", Actor: actor}, b.Record.Owner)
	if err != nil || move.Action.State != seam.JobActionCompletedBeforeDetach {
		t.Errorf("move %v %v", move.Action.State, err)
	}
	fence, err := r.s.FenceForeground(ctx, id, b.Record.Owner, seam.JobFenceParentCancelled)
	if err != nil || fence.Refusal != seam.JobFenceRefusedEnded {
		t.Errorf("fence %v %v", fence.Refusal, err)
	}
	if _, archived, err := r.h.Jobs.ReadRetained("job"); err != nil || !archived {
		t.Fatalf("placement changed %v %v", archived, err)
	}
}
