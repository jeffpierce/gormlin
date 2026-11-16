package dag

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func cancelActionFixture(t *testing.T) (*Store, *Store, *conversation.WorkProducer, seam.WorkProducerIdentity) {
	t.Helper()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	peer, err := jobfiles.Open(h.Files, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	id := seam.WorkProducerIdentity{Kind: producerKind, ResourceID: "run", PrincipalID: "principal", StandingAgentID: "agent", ConversationID: "parent"}
	producer, err := (&conversation.Store{}).NewWorkProducer(context.Background(), id, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	// The peer is a distinct Homes instance over the same root: it shares the
	// plain-file homes and has its own Jobs wrapper and lifecycle gate.
	other := &homes.Homes{Files: h.Files, Settings: h.Settings, Jobs: peer, Usage: h.Usage}
	return &Store{homes: h}, &Store{homes: other}, producer, id
}

func TestCancelActionExactStoppedCapture(t *testing.T) {
	s, peer, producer, id := cancelActionFixture(t)
	w := CancelWork{RunID: "run", TaskID: "task", AttemptID: "attempt", WorkOriginID: "origin", CommandID: "command"}
	a, err := s.BeginCancelAction(context.Background(), w)
	if err != nil {
		t.Fatal(err)
	}
	defer a.ReleaseClaim()
	if err = a.BindProducer(producer, id, NewCancelActionProducerOwner()); err != nil {
		t.Fatal(err)
	}
	if _, err = peer.BeginCancelAction(context.Background(), w); err == nil {
		t.Fatal("peer acquired active action")
	}
	changed := w
	changed.TaskID = "different"
	if _, err = peer.BeginCancelAction(context.Background(), changed); err == nil {
		t.Fatal("changed action acquired same command")
	}
	alias := w
	alias.CommandID = "other-command"
	if _, err = peer.BeginCancelAction(context.Background(), alias); err == nil {
		t.Fatal("same target acquired a different command")
	}
	if err = a.BeginStop(); err != nil {
		t.Fatal(err)
	}
	child := seam.ConversationCoordinate{ConversationID: "child", StandingAgentID: "child-agent"}
	parent := seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "agent"}
	old := seam.ChildStopReceipt{StopID: "stop", Command: seam.ChildStopCommand{CommandID: "older-command", ChildWorkOriginID: w.WorkOriginID, ProducerRevision: 1}, Producer: id, OperationID: "stop-operation", ReceiptID: "stop-receipt", Child: child, Parent: parent}
	if err = a.FinishStop(seam.WorkerRosterStopReply{Disposition: "stopped", Stop: &old}, nil); err != nil {
		t.Fatal(err)
	}
	snap, err := a.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if snap.StopOriginalCommand != "older-command" || snap.CaptureCommand.CommandID == "" || snap.CaptureCommand.Source != snap.Source {
		t.Fatalf("original evidence lost: %+v", snap)
	}
	if err = a.BeginCapture(); err != nil {
		t.Fatal(err)
	}
	obs := seam.ChildResultObservation{ChildWorkOriginID: w.WorkOriginID, Producer: id, Source: snap.Source, ResultID: "result", ReceiptID: "result-receipt", Child: child, Parent: parent}
	if err = a.FinishCapture(obs, nil); err != nil {
		t.Fatal(err)
	}
	if err = a.BeginRecord(); err != nil {
		t.Fatal(err)
	}
	if err = a.FinishRecord(nil); err != nil {
		t.Fatal(err)
	}
	if err = a.Complete(); err != nil {
		t.Fatal(err)
	}
	duplicate, err := peer.BeginCancelAction(context.Background(), w)
	if err != nil {
		t.Fatal(err)
	}
	confirmed, err := duplicate.Snapshot()
	if err != nil || confirmed.Phase != CancelActionRecordReturned || confirmed.Producer != nil || confirmed.Response != "stopped_before_admission" {
		t.Fatalf("completed tombstone lost: %+v %v", confirmed, err)
	}
	if err = duplicate.ReleaseClaim(); err != nil {
		t.Fatal(err)
	}
}

func TestCancelActionUnknownAndKeyset(t *testing.T) {
	s, peer, producer, id := cancelActionFixture(t)
	ctx := context.Background()
	makeWork := func(command seam.OpaqueID) CancelWork {
		return CancelWork{RunID: "run", TaskID: "task", AttemptID: "attempt", WorkOriginID: "origin", CommandID: command}
	}
	a, err := s.BeginCancelAction(ctx, makeWork("a"))
	if err != nil {
		t.Fatal(err)
	}
	if err = a.BindProducer(producer, id, NewCancelActionProducerOwner()); err != nil {
		t.Fatal(err)
	}
	if err = a.BeginStop(); err != nil {
		t.Fatal(err)
	}
	original := errors.New("synthetic stop failure")
	if err = a.FinishStop(seam.WorkerRosterStopReply{}, original); !errors.Is(err, original) {
		t.Fatalf("lost effect error: %v", err)
	}
	if err = a.ReleaseClaim(); err != nil {
		t.Fatal(err)
	}
	other := makeWork("b")
	other.AttemptID, other.WorkOriginID = "attempt-b", "origin-b"
	b, err := s.BeginCancelAction(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	if err = b.ReleaseClaim(); err != nil {
		t.Fatal(err)
	}
	page, cursor, err := peer.ClaimPendingCancelActions(ctx, "", 1)
	if err != nil || len(page) != 1 || cursor == "" {
		t.Fatalf("first page: %d %q %v", len(page), cursor, err)
	}
	first, err := page[0].Snapshot()
	if err != nil || first.Phase != CancelActionStopEntered || first.Work.CommandID != "a" {
		t.Fatalf("lost unknown: %+v %v", first, err)
	}
	if err = page[0].BeginStop(); err == nil {
		t.Fatal("unknown Stop was reissued")
	}
	if err = page[0].ReleaseClaim(); err != nil {
		t.Fatal(err)
	}
	page, _, err = peer.ClaimPendingCancelActions(ctx, cursor, 1)
	if err != nil || len(page) != 1 {
		t.Fatalf("second page: %d %v", len(page), err)
	}
	second, err := page[0].Snapshot()
	if err != nil || second.Work.CommandID != "b" {
		t.Fatalf("held row starved next action: %+v %v", second, err)
	}
	if err = page[0].FinishNoEffect(); err != nil {
		t.Fatal(err)
	}
}

func TestCancelActionProducerCloseKeepsEnteredUnknown(t *testing.T) {
	s, peer, producer, id := cancelActionFixture(t)
	ctx := context.Background()
	w := CancelWork{RunID: "run", TaskID: "task", AttemptID: "attempt", WorkOriginID: "origin", CommandID: "closed-owner"}
	a, err := s.BeginCancelAction(ctx, w)
	if err != nil {
		t.Fatal(err)
	}
	owner := NewCancelActionProducerOwner()
	if err = a.BindProducer(producer, id, owner); err != nil {
		t.Fatal(err)
	}
	if err = a.BeginStop(); err != nil {
		t.Fatal(err)
	}
	owner.Close()
	if err = a.ReleaseClaim(); err != nil {
		t.Fatal(err)
	}
	resumed, err := peer.BeginCancelAction(ctx, w)
	if err != nil {
		t.Fatal(err)
	}
	defer resumed.ReleaseClaim()
	snap, err := resumed.Snapshot()
	if err != nil || snap.ProducerAvailable || !snap.ProducerBound || snap.Phase != CancelActionStopEntered {
		t.Fatalf("lost closed owner evidence: %+v %v", snap, err)
	}
	if err = resumed.BeginStop(); err == nil {
		t.Fatal("closed owner repeated Stop")
	}
	if err = resumed.BindProducer(producer, id, NewCancelActionProducerOwner()); err == nil {
		t.Fatal("closed producer was replaced")
	}
	first, err := resumed.ReportUnconfirmed(CancelActionStopEntered)
	if err != nil || !first {
		t.Fatalf("first report: %v %v", first, err)
	}
	again, err := resumed.ReportUnconfirmed(CancelActionStopEntered)
	if err != nil || again {
		t.Fatalf("repeated report: %v %v", again, err)
	}
}

func TestCancelActionPerRootCapacityPreservesResume(t *testing.T) {
	s, _, _, _ := cancelActionFixture(t)
	other, _, _, _ := cancelActionFixture(t)
	ctx := context.Background()
	w := CancelWork{RunID: "run", TaskID: "task", AttemptID: "attempt", WorkOriginID: "origin", CommandID: "saved"}
	a, err := s.BeginCancelAction(ctx, w)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.ReleaseClaim(); err != nil {
		t.Fatal(err)
	}
	root, err := s.homes.Jobs.TryAuthorityID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var fillers []*cancelActionSlot
	cancelActions.Lock()
	count := 0
	for slot := range cancelActions.slots {
		if slot.generation == root {
			count++
		}
	}
	for count < maxCancelActions {
		slot := &cancelActionSlot{generation: root}
		cancelActions.slots[slot] = struct{}{}
		fillers = append(fillers, slot)
		count++
	}
	cancelActions.Unlock()
	defer func() {
		cancelActions.Lock()
		for _, slot := range fillers {
			delete(cancelActions.slots, slot)
		}
		cancelActions.Unlock()
	}()
	resumed, err := s.BeginCancelAction(ctx, w)
	if err != nil {
		t.Fatalf("exact resume at capacity: %v", err)
	}
	newWork := w
	newWork.CommandID, newWork.AttemptID, newWork.WorkOriginID = "new", "new-attempt", "new-origin"
	_, err = s.BeginCancelAction(ctx, newWork)
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "cancel_action_capacity" {
		t.Fatalf("missing explicit capacity hold: %v", err)
	}
	if err = resumed.FinishNoEffect(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		independent, err := other.BeginCancelAction(ctx, newWork)
		if err == nil {
			if err = independent.FinishNoEffect(); err != nil {
				t.Fatal(err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("unrelated root blocked: %v", err)
		}
		time.Sleep(time.Millisecond)
	}
}
