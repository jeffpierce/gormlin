package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func requireSettlementRetry(t *testing.T, err error) {
	t.Helper()
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeConversationBusy || typed.Retryability != seam.RetryReconcileFirst || typed.UnderlyingCause.Type != "work_rollover_settlement_pending" {
		t.Fatalf("expected retryable settlement, got %v", err)
	}
}

func TestLocalWorkRolloverSettlementVisibility(t *testing.T) {
	ctx := context.Background()
	s, from, to := rehomeFixture(t)
	command, origin, operation := seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID()
	view := seam.ContextRollover{CommandID: command, Phase: "committed", Predecessor: from, Successor: &to, SourceOperationID: operation}
	hub.mu.Lock()
	hub.rollovers[command] = &rolloverRecord{view: view, settling: true}
	hub.rolloverOrder = append(hub.rolloverOrder, command)
	hub.mu.Unlock()
	work.mu.Lock()
	work.invocations[origin] = []workInvocationStored{{OperationID: string(operation)}}
	work.mu.Unlock()
	t.Cleanup(func() {
		hub.mu.Lock()
		delete(hub.rollovers, command)
		for i, id := range hub.rolloverOrder {
			if id == command {
				hub.rolloverOrder = append(hub.rolloverOrder[:i], hub.rolloverOrder[i+1:]...)
				break
			}
		}
		hub.mu.Unlock()
		work.mu.Lock()
		delete(work.invocations, origin)
		delete(work.stops, origin)
		work.mu.Unlock()
	})
	inv := workInvocationStored{OperationID: string(operation)}
	snapshot := seam.WorkExecutionSnapshot{Enrollment: seam.WorkExecutionEnrollment{Target: from}, CurrentTarget: from}
	if err := s.applyExecutionRollover(ctx, &snapshot, inv); err != nil || !snapshot.RolloverPending || snapshot.RolloverCommandID != command || snapshot.CurrentTarget != from {
		t.Fatalf("settling snapshot: %+v %v", snapshot, err)
	}
	cmd := seam.WorkDispatchCommand{WorkOriginID: origin, Sequence: 2, PreviousOperationID: operation, RolloverCommandID: command, Target: to}
	requireSettlementRetry(t, validateWorkContinuationScope(ctx, cmd))
	wrong := cmd
	wrong.PreviousOperationID = seam.NewOpaqueID()
	if err := validateWorkContinuationScope(ctx, wrong); admissionErrorCause(err) != "work_continuation_predecessor" {
		t.Fatalf("wrong predecessor: %v", err)
	}
	work.mu.Lock()
	work.stops[origin] = workStopEntry{}
	work.mu.Unlock()
	if err := validateWorkContinuationScope(ctx, cmd); admissionErrorCode(err) != seam.CodeCancelled {
		t.Fatalf("stop did not take priority: %v", err)
	}
	work.mu.Lock()
	delete(work.stops, origin)
	work.mu.Unlock()
	hub.mu.Lock()
	hub.rollovers[command].settling = false
	hub.mu.Unlock()
	if err := validateWorkContinuationScope(ctx, cmd); err != nil {
		t.Fatalf("settled continuation: %v", err)
	}
	snapshot.RolloverPending = false
	if err := s.applyExecutionRollover(ctx, &snapshot, inv); err != nil || snapshot.CurrentTarget.ConversationID != to.ConversationID {
		t.Fatalf("settled successor: %+v %v", snapshot, err)
	}
}

func TestLocalWakeReadHoldsUnsettledRehome(t *testing.T) {
	ctx := context.Background()
	s, from, to := rehomeFixture(t)
	identity := seam.WorkProducerIdentity{Kind: GoalCommandWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "p", StandingAgentID: from.StandingAgentID, ConversationID: from.ConversationID}
	producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	cmd := seam.WakeCreateCommand{InboxOrigin: "goal", InboxSourceRef: "goal", CommandID: seam.NewOpaqueID(), ProducerRevision: 1, Source: from, Destination: from, ExpectedConfigRevision: 1, Input: seam.TextContent("continue"), Binding: seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}}
	wake, err := s.AdmitWake(ctx, producer, cmd, func(context.Context, seam.WakeAdmission) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	cmd.CommandID = seam.NewOpaqueID()
	other, err := s.AdmitWake(ctx, producer, cmd, func(context.Context, seam.WakeAdmission) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	f := s.flight()
	f.mu.Lock()
	f.inbox[wake.WorkOriginID].claim = &inboxClaimAttempt{}
	f.mu.Unlock()
	_, err = s.ReadInboxWake(ctx, producer, wake.WorkOriginID)
	var claimErr seam.TypedError
	if !errors.As(err, &claimErr) || claimErr.Code != seam.CodeConversationBusy || claimErr.Retryability != seam.RetryReconcileFirst || claimErr.UnderlyingCause.Type != "inbox_claim_recovery_pending" {
		t.Fatalf("claim recovery: %v", err)
	}
	unrelated, err := s.ReadInboxWake(ctx, producer, other.WorkOriginID)
	if err != nil || unrelated.Item.ItemID != other.WorkOriginID {
		t.Fatalf("unrelated wake: %+v %v", unrelated, err)
	}
	f.mu.Lock()
	f.inbox[wake.WorkOriginID].claim = nil
	f.inbox[wake.WorkOriginID].rehome = &inboxRehomeAttempt{from: from.ConversationID, to: to.ConversationID}
	f.mu.Unlock()
	// An item that is itself being moved reports its own move, as a send or a
	// move of the same item does; the rollover-level hold is checked below.
	_, err = s.ReadInboxWake(ctx, producer, wake.WorkOriginID)
	var rehomeErr seam.TypedError
	if !errors.As(err, &rehomeErr) || rehomeErr.Code != seam.CodeConversationBusy || rehomeErr.Retryability != seam.RetryReconcileFirst || rehomeErr.UnderlyingCause.Type != "inbox_rehome_pending" {
		t.Fatalf("item move: %v", err)
	}
	f.mu.Lock()
	f.inbox[wake.WorkOriginID].rehome = nil
	f.mu.Unlock()
	command := seam.NewOpaqueID()
	t.Cleanup(func() { hub.mu.Lock(); delete(hub.rollovers, command); hub.mu.Unlock() })
	hub.mu.Lock()
	hub.rollovers[command] = &rolloverRecord{view: seam.ContextRollover{CommandID: command, Phase: "committed", Predecessor: from, Successor: &to}, settling: true}
	hub.mu.Unlock()
	_, err = s.ReadInboxWake(ctx, producer, wake.WorkOriginID)
	requireSettlementRetry(t, err)
	hub.mu.Lock()
	delete(hub.rollovers, command)
	hub.mu.Unlock()
	item, err := s.ReadInboxWake(ctx, producer, wake.WorkOriginID)
	if err != nil || item.Item.ItemID != wake.WorkOriginID || item.Item.ConversationID != from.ConversationID {
		t.Fatalf("settled wake: %+v %v", item, err)
	}
}

func TestLocalWorkPlanWaitsForRolloverSettlement(t *testing.T) {
	ctx := context.Background()
	s, from, to := rehomeFixture(t)
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "p", StandingAgentID: from.StandingAgentID, ConversationID: from.ConversationID}
	producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	origin, operation, command := seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID()
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: operation}, ConversationID: from.ConversationID, StandingAgentID: from.StandingAgentID}
	if err = admitDispatchIntent(dispatchIntent{OperationID: string(operation), ConversationID: string(from.ConversationID), CommandJSON: "{}", State: "completed", Accepted: accepted}); err != nil {
		t.Fatal(err)
	}
	result, err := json.Marshal(seam.Result{Envelope: seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: operation}, Outcome: seam.OutcomeCompleted})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = storeJournalFrame(seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: from.ConversationID}, OperationID: operation, EventKey: "result", SchemaVersion: seam.SchemaResult, Payload: result}); err != nil {
		t.Fatal(err)
	}
	work.mu.Lock()
	work.origins[origin] = workOriginEntry{producer: identity}
	work.enrollments[origin] = workEnrollEntry{enrollment: seam.WorkExecutionEnrollment{Target: from, OriginKind: "child", Producer: identity}}
	work.invocations[origin] = []workInvocationStored{{OperationID: string(operation), Invocation: seam.WorkInvocation{Sequence: 1, Accepted: accepted}}}
	work.mu.Unlock()
	hub.mu.Lock()
	hub.rollovers[command] = &rolloverRecord{view: seam.ContextRollover{CommandID: command, Phase: "committed", Predecessor: from, Successor: &to, SourceOperationID: operation}, settling: true}
	hub.rolloverOrder = append(hub.rolloverOrder, command)
	hub.mu.Unlock()
	t.Cleanup(func() {
		work.mu.Lock()
		delete(work.origins, origin)
		delete(work.enrollments, origin)
		delete(work.invocations, origin)
		work.mu.Unlock()
		journal.mu.Lock()
		delete(journal.intents, string(operation))
		journal.mu.Unlock()
		hub.mu.Lock()
		delete(hub.rollovers, command)
		for i, id := range hub.rolloverOrder {
			if id == command {
				hub.rolloverOrder = append(hub.rolloverOrder[:i], hub.rolloverOrder[i+1:]...)
				break
			}
		}
		hub.mu.Unlock()
	})
	_, err = s.PrepareWorkExecutionPlan(ctx, producer, seam.WorkExecutionPlanRequest{WorkOriginID: origin, ProducerRevision: 1, ExpectedConfigRevision: 1, Target: to})
	requireSettlementRetry(t, err)
	work.mu.Lock()
	plans := len(work.plans[origin])
	work.mu.Unlock()
	if plans != 0 {
		t.Fatal("settling rollover created a new command")
	}
}
