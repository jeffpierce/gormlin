package heartbeatruntime

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// What became of the queued inbox item ends the run, and releasing an old run
// neither touches the newer one nor queues anything.
func TestAnInboxItemThatWillNeverRunEndsItsRun(t *testing.T) {
	f := newRunFixture(t)
	ctx := context.Background()
	f.pass(0)
	if err := f.inbox.FinishInbox(ctx, []seam.OpaqueID{f.queued()[0].ItemID}, "", seam.InboxStateFailed, "no_model"); err != nil {
		t.Fatal(err)
	}
	failed := f.last()
	f.pass(time.Hour)
	second := f.last()
	if second.DueSequence != 2 || heartbeat.RunEnded(second) || len(f.queued()) != 1 {
		t.Fatalf("the due after a failed delivery: %+v", second)
	}
	if n := strings.Count(f.logs.String(), "msg=heartbeat.occurrence_resolved"); n != 1 {
		t.Fatalf("%d lines for one end:\n%s", n, f.logs.String())
	}
	released, err := f.service.Release(ctx, f.chat.Endpoint, seam.HeartbeatReleaseCommand{CommandID: seam.NewOpaqueID(), OccurrenceID: failed.OccurrenceID})
	if err != nil || released.Resolution != seam.HeartbeatResolutionOperatorReleased {
		t.Fatalf("release of a run that no longer blocks: %+v %v", released, err)
	}
	f.pass(time.Hour)
	if items := f.queued(); len(items) != 1 || items[0].ItemID != second.WakeOriginID || f.last().OccurrenceID != second.OccurrenceID || len(f.service.ScheduleAlerts(ctx)) != 0 {
		t.Fatalf("after releasing the old run: inbox=%+v last=%+v", items, f.last())
	}
	if _, err = f.inbox.EditInbox(ctx, seam.InboxMutation{AttachmentCoordinate: f.chat, ItemID: second.WakeOriginID}, true); err != nil {
		t.Fatal(err)
	}
	f.pass(0)
	if third := f.last(); third.DueSequence != 3 || len(f.queued()) != 1 || len(f.service.ScheduleAlerts(ctx)) != 0 {
		t.Fatalf("the due after the operator took a run back: %+v", third)
	}
}

// A run that is over can be released although its inbox item can no longer be
// withdrawn; the same item under a run still open refuses the release.
func TestReleaseOfAnEndedRunNeedsNoWithdrawal(t *testing.T) {
	f := newRunFixture(t)
	ctx := context.Background()
	f.pass(0)
	if err := f.inbox.FinishInbox(ctx, []seam.OpaqueID{f.last().WakeOriginID}, "", seam.InboxStateDelivered, ""); err != nil {
		t.Fatal(err)
	}
	release := func() (seam.HeartbeatOccurrence, error) {
		return f.service.Release(ctx, f.chat.Endpoint, seam.HeartbeatReleaseCommand{CommandID: seam.NewOpaqueID(), OccurrenceID: f.last().OccurrenceID})
	}
	if o, err := release(); err == nil {
		t.Fatalf("a delivered run that is still open was released: %+v", o)
	}
	f.end(seam.HeartbeatResolutionInterrupted, "cut off")
	if o, err := release(); err != nil || o.Resolution != seam.HeartbeatResolutionOperatorReleased || f.schedule().LastHoldReason != "" {
		t.Fatalf("release of the ended run: %+v %v", o, err)
	}
}

func TestAnAcceptedRunWithNoResultIsStillRunning(t *testing.T) {
	accepted := &seam.Accepted{State: seam.AcceptanceAccepted}
	// How a run looks that waits on a permission question or at a ceiling, also
	// when its delivery to the model is already settled.
	for _, state := range []seam.InboxState{seam.InboxStatePending, seam.InboxStatePreparing, seam.InboxStateDelivered, seam.InboxStateFailed} {
		if end, ended := wakeEnd(seam.InboxDelivery{Item: seam.InboxItem{State: state}, Accepted: accepted}, nil); ended {
			t.Fatalf("an accepted run with its item %s ended as %+v", state, end)
		}
	}
	if _, ended := wakeEnd(seam.InboxDelivery{}, context.DeadlineExceeded); ended {
		t.Fatal("a result that could not be read ended the run")
	}
	end, ended := wakeEnd(seam.InboxDelivery{Accepted: accepted, Result: &seam.Result{Outcome: seam.OutcomeHeld, ReceiptID: "receipt"}}, nil)
	if !ended || end.Resolution != seam.HeartbeatResolutionHeld || end.ReferenceID != "receipt" {
		t.Fatalf("a held result = %+v ended=%v", end, ended)
	}
}
