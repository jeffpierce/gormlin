package conversation

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGuardedUnadmittedStopQualifiesCommitAndReplay(t *testing.T) {
	s, producer, dispatch, _, _ := workStopFixture(t)
	command := seam.ChildStopCommand{CommandID: seam.NewOpaqueID(), ChildWorkOriginID: dispatch.command.WorkOriginID, ProducerRevision: 1}
	denied := errors.New("scope changed")
	active := false
	allow := false
	guard := ChildControlGuard(func(context.Context) (func() (func(), error), func(), error) {
		active = true
		return func() (func(), error) {
			if !allow {
				return nil, denied
			}
			return func() {}, nil
		}, func() { active = false }, nil
	})
	if _, err := s.StopUnadmittedChildWithGuard(context.Background(), producer, command, guard); !errors.Is(err, denied) || active {
		t.Fatalf("changed authority did not refuse and release: %v", err)
	}
	if saved, err := readChildStop(context.Background(), producer, command.ChildWorkOriginID); err != nil || saved != nil {
		t.Fatalf("refused guard created a stop: %+v %v", saved, err)
	}
	allow = true
	first, err := s.StopUnadmittedChildWithGuard(context.Background(), producer, command, guard)
	if err != nil || first.Stop == nil || active {
		t.Fatalf("guarded stop failed or retained scope: %+v %v", first, err)
	}
	second, err := s.StopUnadmittedChildWithGuard(context.Background(), producer, command, guard)
	if err != nil || second.Stop == nil || second.Stop.StopID != first.Stop.StopID || active {
		t.Fatalf("guarded replay changed the stop: %+v %v", second, err)
	}
	allow = false
	if _, err = s.StopUnadmittedChildWithGuard(context.Background(), producer, command, guard); !errors.Is(err, denied) || active {
		t.Fatalf("replay ignored changed authority: %v", err)
	}
}

func TestGuardLatestChildCancellationRequiresOriginalOperation(t *testing.T) {
	s, producer, dispatch, command, accepted := workStopFixture(t)
	if _, err := dispatch.BeginWorkDispatch(context.Background(), command, accepted); err != nil {
		t.Fatal(err)
	}
	active := false
	guard := ChildControlGuard(func(context.Context) (func() (func(), error), func(), error) {
		active = true
		return func() (func(), error) { return func() {}, nil }, func() { active = false }, nil
	})
	if _, err := s.GuardLatestChildWorkCancellation(context.Background(), producer, dispatch.command.WorkOriginID, "wrong-operation", guard); err == nil || active {
		t.Fatalf("wrong operation passed or scope leaked: %v", err)
	}
	release, err := s.GuardLatestChildWorkCancellation(context.Background(), producer, dispatch.command.WorkOriginID, accepted.OperationID, guard)
	if err != nil || release == nil || !active {
		t.Fatalf("exact operation was not guarded: %v", err)
	}
	release()
	release()
	if active {
		t.Fatal("cancellation guard did not release")
	}
}
