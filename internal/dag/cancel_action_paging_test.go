package dag

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func beginCancelActionEventually(t *testing.T, s *Store, w CancelWork) *CancelAction {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		a, err := s.BeginCancelAction(context.Background(), w)
		if err == nil {
			return a
		}
		var typed seam.TypedError
		busy := errors.Is(err, jobfiles.ErrFinalizationBusy) || (errors.As(err, &typed) && typed.UnderlyingCause.Type == "cancel_action_pending")
		if !busy || time.Now().After(deadline) {
			t.Fatalf("begin action: %v", err)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestCancelActionPagingSkipsCompletedTombstones(t *testing.T) {
	s, peer, producer, identity := cancelActionFixture(t)
	ctx := context.Background()
	owner := NewCancelActionProducerOwner()
	defer owner.Close()
	for i := 0; i < 96; i++ {
		w := CancelWork{RunID: "run", TaskID: seam.OpaqueID(fmt.Sprintf("task-%03d", i)), AttemptID: seam.OpaqueID(fmt.Sprintf("attempt-%03d", i)), WorkOriginID: seam.OpaqueID(fmt.Sprintf("origin-%03d", i)), CommandID: seam.OpaqueID(fmt.Sprintf("a-%03d", i))}
		a := beginCancelActionEventually(t, s, w)
		if err := a.BindProducer(producer, identity, owner); err != nil {
			t.Fatal(err)
		}
		if err := a.BeginStop(); err != nil {
			t.Fatal(err)
		}
		inv := &seam.WorkInvocation{WorkOriginID: w.WorkOriginID, Command: seam.WorkDispatchCommand{WorkOriginID: w.WorkOriginID}, Accepted: seam.Accepted{Envelope: seam.Envelope{OperationID: "operation"}}}
		if err := a.FinishStop(seam.WorkerRosterStopReply{Disposition: "already_finished", Invocation: inv}, nil); err != nil {
			t.Fatal(err)
		}
		if err := a.BeginMessageCancel(); err != nil {
			t.Fatal(err)
		}
		if err := a.FinishMessageCancel(seam.CompletedBeforeCancel, nil); err != nil {
			t.Fatal(err)
		}
		if err := a.BeginRecord(); err != nil {
			t.Fatal(err)
		}
		if err := a.FinishRecord(nil); err != nil {
			t.Fatal(err)
		}
		if err := a.ReleaseClaim(); err != nil {
			t.Fatal(err)
		}
	}
	activeWork := CancelWork{RunID: "run", TaskID: "active-task", AttemptID: "active-attempt", WorkOriginID: "active-origin", CommandID: "x-active"}
	active := beginCancelActionEventually(t, s, activeWork)
	defer active.FinishNoEffect()
	liveWork := CancelWork{RunID: "run", TaskID: "live-task", AttemptID: "live-attempt", WorkOriginID: "live-origin", CommandID: "z-live"}
	live := beginCancelActionEventually(t, s, liveWork)
	if err := live.ReleaseClaim(); err != nil {
		t.Fatal(err)
	}
	page, next, err := peer.ClaimPendingCancelActions(ctx, "", 1)
	if err != nil || len(page) != 1 || next != "" {
		t.Fatalf("pending page: %d %q %v", len(page), next, err)
	}
	snapshot, err := page[0].Snapshot()
	if err != nil || snapshot.Work != liveWork {
		t.Fatalf("tombstones hid live target: %+v %v", snapshot, err)
	}
	if err = page[0].FinishNoEffect(); err != nil {
		t.Fatal(err)
	}
	first := CancelWork{RunID: "run", TaskID: "task-000", AttemptID: "attempt-000", WorkOriginID: "origin-000", CommandID: "a-000"}
	tombstone := beginCancelActionEventually(t, peer, first)
	snapshot, err = tombstone.Snapshot()
	if err != nil || snapshot.Phase != CancelActionRecordReturned {
		t.Fatalf("exact tombstone lookup lost: %+v %v", snapshot, err)
	}
	if err = tombstone.ReleaseClaim(); err != nil {
		t.Fatal(err)
	}
}
