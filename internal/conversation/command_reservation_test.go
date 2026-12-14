package conversation

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func requireCommandConflict(t *testing.T, err error) {
	t.Helper()
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeConversationActionConflict {
		t.Fatalf("expected command conflict, got %v", err)
	}
}

// Exercise real entry owners while a distinct action owns the same command.
// No provider, host-process observation, or network is invoked.
func TestCommandReservationStopsCrossActionBeforeInboxEffects(t *testing.T) {
	s, target, items := claimFixture(t)
	cmd := claimCommand(target, items)
	claim, err := reserveOwnedCommand(commandOwnerOrphan, cmd.CommandID, struct{ Target string }{"other"})
	if err != nil {
		t.Fatal(err)
	}
	defer claim.finish(true)
	op := seam.NewOpaqueID()
	err = s.BeginDispatch(context.Background(), cmd, seam.Accepted{Envelope: seam.Envelope{OperationID: op, ConfigRevision: seam.ConfigRevisionInt(1)}})
	requireCommandConflict(t, err)
	if _, ok := dispatchIntentFor(string(op)); ok {
		t.Fatal("conflicting dispatch installed an owner")
	}
	for _, item := range items {
		got, ok := s.ReadInboxItem(item.ItemID)
		if !ok || got.State != "pending" || got.OperationID != "" {
			t.Fatalf("conflicting dispatch touched inbox: %+v", got)
		}
	}
	_, _, dispatch, send, accepted := workStopFixture(t)
	dispatch.command.CommandID = cmd.CommandID
	if _, _, err = dispatch.RecordWorkDecision(context.Background(), send, accepted, seam.OutcomeFailed); err == nil {
		t.Fatal("conflicting work decision was recorded")
	} else {
		requireCommandConflict(t, err)
	}
}

func TestCompletedOrphanAndNativeCommandsReplayOnlyExactRequest(t *testing.T) {
	s := &Store{log: slog.Default()}
	for _, action := range []string{"orphan", "native"} {
		t.Run(action, func(t *testing.T) {
			cmd := seam.OrphanReleaseCommand{OrphanInspectRequest: seam.OrphanInspectRequest{OperationID: seam.NewOpaqueID(), AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal", HostID: "host"}}}, CommandID: seam.NewOpaqueID()}
			kind := commandOwnerOrphan
			if action == "native" {
				kind = commandOwnerNative
			}
			claim, err := reserveOwnedCommand(kind, cmd.CommandID, orphanCommandReservationIdentity(cmd))
			if err != nil {
				t.Fatal(err)
			}
			base := seam.OrphanReleaseReply{CommandID: cmd.CommandID, OperationID: cmd.OperationID, ReceiptID: seam.NewOpaqueID()}
			if action == "orphan" {
				orphanMem.mu.Lock()
				orphanMem.releases[cmd.CommandID] = orphanReleaseRecord{Reply: base, RequestDigest: claim.digest, RequestQualified: true, Complete: true}
				orphanMem.mu.Unlock()
				t.Cleanup(func() { orphanMem.mu.Lock(); delete(orphanMem.releases, cmd.CommandID); orphanMem.mu.Unlock() })
			} else {
				live.mu.Lock()
				live.abandoned[cmd.OperationID] = seam.NativeOrphanReleaseReply{OrphanReleaseReply: base}
				abandonedRequests[cmd.OperationID] = nativeAbandonRequest{digest: claim.digest, qualified: true, complete: true}
				live.mu.Unlock()
				t.Cleanup(func() {
					live.mu.Lock()
					delete(live.abandoned, cmd.OperationID)
					delete(abandonedRequests, cmd.OperationID)
					live.mu.Unlock()
				})
			}
			claim.finish(true)
			if action == "orphan" {
				got, err := s.ReleaseOrphan(context.Background(), cmd)
				if err != nil || got.ReceiptID != base.ReceiptID {
					t.Fatalf("exact release replay: %+v %v", got, err)
				}
			} else {
				got, err := s.AbandonNativeOrphan(context.Background(), cmd)
				if err != nil || got.ReceiptID != base.ReceiptID {
					t.Fatalf("exact abandonment replay: %+v %v", got, err)
				}
			}
			cmd.Endpoint.PrincipalID = "other-principal"
			if action == "orphan" {
				_, err = s.ReleaseOrphan(context.Background(), cmd)
			} else {
				_, err = s.AbandonNativeOrphan(context.Background(), cmd)
			}
			requireCommandConflict(t, err)
		})
	}
}

func TestCommandReservationResumesUncertainClaim(t *testing.T) {
	id, op := seam.NewOpaqueID(), seam.NewOpaqueID()
	request := struct{ Value string }{"original"}
	claim, err := reserveOwnedCommand(commandOwnerDispatch, id, request)
	if err != nil {
		t.Fatal(err)
	}
	defer claim.finish(true)
	if got := claim.EffectState(op); got != "unknown" {
		t.Fatalf("unbound operation effect state %q", got)
	}
	if err = claim.BindOperation(op); err != nil {
		t.Fatal(err)
	}
	if got := claim.EffectState(op); got != "no_effect" {
		t.Fatalf("bound pre-effect state %q", got)
	}
	if err = claim.BindOperation("different-operation"); err != nil {
		t.Fatalf("binding another operation: %v", err)
	}
	if err = claim.MarkPossibleEffect(op); err != nil {
		t.Fatal(err)
	}
	// Only a command whose decision record is still being retained keeps its claim.
	work.mu.Lock()
	work.pendingDecisions[id] = &pendingWorkDecision{}
	work.mu.Unlock()
	t.Cleanup(func() { work.mu.Lock(); delete(work.pendingDecisions, id); work.mu.Unlock() })
	claim.Finish(false)
	if _, err = resumeOwnedCommand(commandOwnerOrphan, id, request, op); err == nil {
		t.Fatal("another action's claim resumed")
	}
	// The retry resumes this id's kept claim; its own request and operation are
	// not compared against the earlier attempt's.
	resumed, err := resumeOwnedCommand(commandOwnerDispatch, id, struct{ Value string }{"changed"}, "wrong-operation")
	if err != nil || resumed != claim {
		t.Fatalf("kept claim did not resume: %v", err)
	}
	if got := resumed.EffectState(op); got != "possible_effect" {
		t.Fatalf("effect state %q", got)
	}
	if got := resumed.EffectState("other"); got != "unknown" {
		t.Fatalf("wrong operation effect state %q", got)
	}
	// A claim that is still running is the busy answer, not a resume.
	if _, err = resumeOwnedCommand(commandOwnerDispatch, id, request, op); err == nil {
		t.Fatal("a running claim resumed")
	}
}

func TestCommandReservationQualifiesHostOnlyProvenance(t *testing.T) {
	cmd := seam.SendCommand{CommandID: seam.NewOpaqueID(), Origin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: seam.SurfaceEndpoint{PrincipalID: "principal-a"}}}}
	claim, err := reserveOwnedCommand(commandOwnerDispatch, cmd.CommandID, guiCommandReservationIdentity(cmd))
	if err != nil {
		t.Fatal(err)
	}
	defer claim.finish(true)
	changed := cmd
	origin := *cmd.Origin
	origin.Endpoint.PrincipalID = "principal-b"
	changed.Origin = &origin
	_, err = reserveOwnedCommand(commandOwnerDispatch, cmd.CommandID, guiCommandReservationIdentity(changed))
	requireCommandConflict(t, err)

	action := seam.OrphanReleaseCommand{CommandID: seam.NewOpaqueID(), OrphanInspectRequest: seam.OrphanInspectRequest{Recovery: &seam.WorkerRecoveryInvocation{Actor: seam.LiveControlActor{DAG: &seam.DAGWorkerIdentity{Origin: seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: seam.SurfaceEndpoint{PrincipalID: "dag-a"}}}}}}}}
	orphan, err := reserveOwnedCommand(commandOwnerNative, action.CommandID, orphanCommandReservationIdentity(action))
	if err != nil {
		t.Fatal(err)
	}
	defer orphan.finish(true)
	action.Recovery.Actor.DAG.Origin.Endpoint.PrincipalID = "dag-b"
	_, err = reserveOwnedCommand(commandOwnerNative, action.CommandID, orphanCommandReservationIdentity(action))
	requireCommandConflict(t, err)
}

// The kept ("uncertain") claim used to stay for the life of the process unless a
// work reconcile resumed it, so a send that ended after its effect mark held its
// command id (and one of 4096 slots) forever. Once the outcome is known the claim
// is dropped: a command that was never admitted may be sent again, one that was
// admitted is refused by its owner record as already sent.
func TestCommandClaimIsDroppedOnceOutcomeIsKnown(t *testing.T) {
	id, op := seam.NewOpaqueID(), seam.NewOpaqueID()
	request := struct{ Value string }{"gui"}
	claim, err := reserveOwnedCommand(commandOwnerDispatch, id, request)
	if err != nil {
		t.Fatal(err)
	}
	if err = claim.MarkPossibleEffect(op); err != nil {
		t.Fatal(err)
	}
	claim.Finish(false)
	pendingCommands.Lock()
	_, kept := pendingCommands.entries[id]
	pendingCommands.Unlock()
	if kept {
		t.Fatal("a command that ended without a result kept its claim")
	}
	again, err := reserveOwnedCommand(commandOwnerDispatch, id, request)
	if err != nil || again.existing {
		t.Fatalf("a command that was never admitted was not free to send again: %v", err)
	}
	// Admitted: the dispatch intent is the owner, so the resend is refused as already sent.
	if err = admitCommandIntentForTest(id, op); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { journal.mu.Lock(); delete(journal.intents, string(op)); journal.mu.Unlock() })
	again.finish(true)
	resend, err := reserveOwnedCommand(commandOwnerDispatch, id, request)
	if err != nil {
		t.Fatalf("reserve after admission: %v", err)
	}
	defer resend.finish(true)
	if !resend.existing {
		t.Fatal("a resend of an admitted command did not meet its owner record")
	}
}

func admitCommandIntentForTest(command, operation seam.OpaqueID) error {
	return admitDispatchIntent(dispatchIntent{OperationID: string(operation), CommandID: string(command), ConversationID: "conversation", State: "accepted", Active: true})
}
