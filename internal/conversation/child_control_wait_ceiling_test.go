package conversation

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestChildStopWaitCeilingReturnsUnsettledAndLogsCause(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	s, producer, dispatch, _, _ := workStopFixture(t)
	command := seam.ChildStopCommand{CommandID: seam.NewOpaqueID(), ChildWorkOriginID: dispatch.command.WorkOriginID, ProducerRevision: 1}
	guard := ChildControlGuard(func(context.Context) (func() (func(), error), func(), error) {
		return func() (func(), error) { return func() {}, nil }, func() {}, nil
	})
	first, err := s.StopUnadmittedChildWithGuard(ctx, producer, command, guard)
	if err != nil || first.Stop == nil {
		t.Fatalf("initial stop: %+v %v", first, err)
	}

	var logs strings.Builder
	s.log = slog.New(slog.NewTextHandler(&logs, nil))
	boundary := workAdmissionBoundaryFor(command.ChildWorkOriginID)
	boundary.mu.Lock()
	boundary.controlWaitCeiling = 15 * time.Millisecond
	boundary.pending = &pendingWorkAdmission{operation: "never-settling-admission", producer: producer.identity}
	signalWorkAdmissionBoundaryLocked(boundary)
	boundary.mu.Unlock()
	t.Cleanup(func() {
		boundary.mu.Lock()
		boundary.pending = nil
		boundary.controlWaitCeiling = 0
		signalWorkAdmissionBoundaryLocked(boundary)
		boundary.mu.Unlock()
	})

	_, err = s.StopUnadmittedChildWithGuard(ctx, producer, command, guard)
	assertChildWaitCeiling(t, err, logs.String(), command.ChildWorkOriginID, "never-settling-admission")
}

func TestChildCancellationWaitCeilingReturnsUnsettledAndLogsCause(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	s, producer, dispatch, command, accepted := workStopFixture(t)
	if _, err := dispatch.BeginWorkDispatch(ctx, command, accepted); err != nil {
		t.Fatal(err)
	}
	origin := dispatch.command.WorkOriginID
	var logs strings.Builder
	s.log = slog.New(slog.NewTextHandler(&logs, nil))
	boundary := workAdmissionBoundaryFor(origin)
	boundary.mu.Lock()
	boundary.controlWaitCeiling = 15 * time.Millisecond
	boundary.pending = &pendingWorkAdmission{operation: "never-settling-cancel-admission", producer: producer.identity}
	signalWorkAdmissionBoundaryLocked(boundary)
	boundary.mu.Unlock()
	t.Cleanup(func() {
		boundary.mu.Lock()
		boundary.pending = nil
		boundary.controlWaitCeiling = 0
		signalWorkAdmissionBoundaryLocked(boundary)
		boundary.mu.Unlock()
	})

	_, err := s.GuardLatestChildWorkCancellation(ctx, producer, origin, accepted.OperationID, nil)
	assertChildWaitCeiling(t, err, logs.String(), origin, "never-settling-cancel-admission")
}

func assertChildWaitCeiling(t *testing.T, err error, logs string, origin, operation seam.OpaqueID) {
	t.Helper()
	var unsettled *seam.WorkAdmissionUnsettledError
	if !errors.As(err, &unsettled) || unsettled.OperationID != operation {
		t.Fatalf("ceiling refusal = %v", err)
	}
	var cause seam.TypedError
	if !errors.As(err, &cause) || cause.UnderlyingCause.Type != "child_control_pending" {
		t.Fatalf("ceiling cause = %#v (%v)", cause, err)
	}
	for _, expected := range []string{"conversation.child.control_wait_ceiling", "work_origin_id=" + string(origin),
		"pending_operation_id=" + string(operation), "ceiling=15ms"} {
		if !strings.Contains(logs, expected) {
			t.Fatalf("ceiling log missing %q: %s", expected, logs)
		}
	}
}
