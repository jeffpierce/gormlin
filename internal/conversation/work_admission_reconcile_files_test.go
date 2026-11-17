package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The original process owner and exact command claim are retained after a
// local append refusal; the helper must reuse both rather than dispatch again.
func pendingWorkResumeFixture(t *testing.T) (*Store, *WorkDispatch, seam.SendCommand, seam.Accepted, context.Context, *commandClaim) {
	t.Helper()
	s, _, dispatch, cmd, accepted := workStopFixture(t)
	choice := seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", CredentialReference: "credential", BillingLaneID: "payer", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}
	accepted.SelectedRouteModel = &seam.RouteModelCoordinate{RouteModelIntent: choice}
	barrier := &appendBarrier{Context: context.Background(), entered: make(chan struct{}), release: make(chan struct{}), failure: errors.New("synthetic append refusal")}
	done := make(chan error, 1)
	go func() { _, err := dispatch.BeginWorkDispatchWithStop(barrier, cmd, accepted, nil); done <- err }()
	select {
	case <-barrier.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("admission did not reach append")
	}
	close(barrier.release)
	var unsettled *seam.WorkAdmissionUnsettledError
	if err := <-done; !errors.As(err, &unsettled) || unsettled.OperationID != accepted.OperationID {
		t.Fatalf("original admission not held: %v", err)
	}
	claim, err := resumeOwnedCommand(commandOwnerDispatch, dispatch.command.CommandID, workCommandReservationIdentity(dispatch.command, dispatch.producer.identity), accepted.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { claim.finish(true) })
	return s, dispatch, cmd, accepted, withCommandClaim(context.Background(), claim), claim
}

func TestWorkAdmissionReconcileRefusesChangedAndTornEvidence(t *testing.T) {
	s, dispatch, cmd, accepted, ctx, _ := pendingWorkResumeFixture(t)
	changed := accepted
	changed.ReceiptID = seam.NewOpaqueID()
	if err := s.reconcileDispatchAdmission(ctx, cmd, changed, &dispatch.command); err == nil {
		t.Fatal("changed acceptance was reconciled")
	}
	path, _, err := s.transcriptFiles.path(string(cmd.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString(`{"kind":"admission"`); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.reconcileDispatchAdmission(ctx, cmd, accepted, &dispatch.command); err == nil {
		t.Fatal("torn admission was treated as absent")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(before) {
		t.Fatalf("torn evidence changed: %v", err)
	}
}

func TestWorkAdmissionReconcileRefusesArchivedTranscript(t *testing.T) {
	s, dispatch, cmd, accepted, ctx, _ := pendingWorkResumeFixture(t)
	active, _, err := s.transcriptFiles.path(string(cmd.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	archived, err := s.transcriptFiles.archivePath(string(cmd.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.transcriptFiles.moveToArchive(string(cmd.ConversationID)); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(archived)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.reconcileDispatchAdmission(ctx, cmd, accepted, &dispatch.command); err == nil {
		t.Fatal("archived conversation was reconciled as active")
	}
	if _, err = os.Stat(active); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("active transcript was recreated: %v", err)
	}
	after, err := os.ReadFile(archived)
	if err != nil || string(after) != string(before) {
		t.Fatalf("archived transcript changed: %v", err)
	}
}

func TestWorkAdmissionReconcilePreservesConflictingAdmission(t *testing.T) {
	for _, conflict := range []string{"same-operation-changed-receipt", "same-sequence-other-command"} {
		t.Run(conflict, func(t *testing.T) {
			s, dispatch, cmd, accepted, ctx, _ := pendingWorkResumeFixture(t)
			retained, frozen := accepted, dispatch.command
			retained.Delivery, retained.Input, retained.InboxItems = nil, &cmd.Input, cmd.InboxBatch
			if conflict == "same-operation-changed-receipt" {
				retained.ReceiptID = seam.NewOpaqueID()
			} else {
				retained.OperationID, retained.CommandID = seam.NewOpaqueID(), seam.NewOpaqueID()
				frozen.CommandID = retained.CommandID
			}
			raw, err := json.Marshal(retained)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.transcriptFiles.AppendWorkAdmission(context.Background(), string(cmd.ConversationID), string(retained.OperationID), int64(cmd.ExpectedConversationGeneration), raw, *cmd.Origin, frozen); err != nil {
				t.Fatal(err)
			}
			path, _, err := s.transcriptFiles.path(string(cmd.ConversationID))
			if err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err = s.reconcileDispatchAdmission(ctx, cmd, accepted, &dispatch.command); err == nil {
				t.Fatal("conflicting retained admission was accepted")
			}
			after, err := os.ReadFile(path)
			if err != nil || string(after) != string(before) {
				t.Fatalf("conflicting admission was changed: %v", err)
			}
		})
	}
}

func TestWorkAdmissionReconcileRefusesChangedAcceptedFrame(t *testing.T) {
	s, dispatch, cmd, accepted, ctx, _ := pendingWorkResumeFixture(t)
	changed := accepted
	changed.ReceiptID = seam.NewOpaqueID()
	raw, err := json.Marshal(changed)
	if err != nil {
		t.Fatal(err)
	}
	frame := seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: cmd.ConversationID}, OperationID: accepted.OperationID, SchemaVersion: seam.SchemaAccepted, EventKey: "accepted", Payload: raw, CreatedAt: accepted.CreatedAt}
	if _, err = appendFrame(context.Background(), frame); err != nil {
		t.Fatal(err)
	}
	if err = s.reconcileDispatchAdmission(ctx, cmd, accepted, &dispatch.command); err == nil {
		t.Fatal("changed accepted frame was reused")
	}
	retained, ok := journalFrameFor(accepted.OperationID, "accepted")
	if !ok || string(retained.Payload) != string(raw) {
		t.Fatal("changed frame evidence was overwritten")
	}
}
