package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type decisionRefusalSink struct{}

func (decisionRefusalSink) Emit(seam.StreamEvent) error { return nil }
func (decisionRefusalSink) Accepted(seam.Accepted) error {
	return errors.New("decision witness sink failure")
}
func (decisionRefusalSink) Result(seam.Result) error    { return nil }
func (decisionRefusalSink) Error(seam.ErrorEvent) error { return nil }
func decisionReceiptFor(d *seam.WorkAdmissionDecision) *decisionReceipt {
	if d == nil {
		return nil
	}
	out := &decisionReceipt{DecisionID: d.DecisionID, ReceiptID: d.ReceiptID, OriginID: d.WorkOriginID, Command: d.Command, RequestDigest: d.RequestDigest, Outcome: d.Outcome}
	if d.Observation.Error != nil {
		out.RefusalCode = d.Observation.Error.Code
		out.RefusalCause = d.Observation.Error.UnderlyingCause.Type
	}
	return out
}

func decisionOrigin(ctx context.Context, p *profile, intent seam.WorkBindingIntent) (*conversation.WorkProducer, seam.ConversationMutation, seam.WorkDispatchCommand, error) {
	rawRoute, err := p.store.EnsureStandingRoute(ctx)
	if err != nil {
		return nil, seam.ConversationMutation{}, seam.WorkDispatchCommand{}, err
	}
	parent, err := p.store.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: p.endpoint}, StandingRouteID: rawRoute.RouteID, ExpectedRouteRevision: rawRoute.Revision, Title: "decision witness parent"})
	if err != nil {
		return nil, seam.ConversationMutation{}, seam.WorkDispatchCommand{}, err
	}
	if err := detachParentAttachment(ctx, p, parent); err != nil {
		return nil, seam.ConversationMutation{}, seam.WorkDispatchCommand{}, err
	}
	producerID := seam.WorkProducerIdentity{Kind: "conversation.new.receipt", ResourceID: parent.ReceiptID, PrincipalID: p.endpoint.PrincipalID, StandingAgentID: parent.Conversation.StandingAgentID, ConversationID: parent.Conversation.ConversationID}
	producer, err := producerFor(ctx, p, producerID, parent.CatalogRevision)
	if err != nil {
		return nil, seam.ConversationMutation{}, seam.WorkDispatchCommand{}, err
	}
	child, err := p.store.AdmitChild(ctx, producer, seam.ChildCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: parent.CatalogRevision, Source: parent.Conversation, Destination: parent.Conversation, ChildStandingAgentID: parent.Conversation.StandingAgentID, Binding: intent, ExpectedConfigRevision: p.snapshot.Revision, Title: "decision witness child", Input: seam.TextContent("Return exactly DECISION_WITNESS_OK. Do not use tools, commands, or files.")})
	if err != nil {
		return nil, seam.ConversationMutation{}, seam.WorkDispatchCommand{}, err
	}
	cmd := seam.WorkDispatchCommand{CommandID: seam.NewOpaqueID(), WorkOriginID: child.WorkOriginID, ProducerRevision: parent.CatalogRevision, Target: child.Child, ExpectedConfigRevision: p.snapshot.Revision, Stream: false}
	return producer, parent, cmd, nil
}

func createDecision(ctx context.Context, f flags, r receipt) (out receipt, runErr error) {
	p, err := openProfile(ctx, f, true)
	if err != nil {
		return r, err
	}
	defer func() {
		if closeErr := p.close(); closeErr != nil && runErr == nil {
			runErr = closeErr
		}
	}()
	r.LedgerIdentity = p.ledger.Identity()
	intent, coord, err := bindingIntent(p.snapshot)
	if err != nil {
		return r, err
	}
	producer, parent, cmd, err := decisionOrigin(ctx, p, intent)
	if err != nil {
		return r, err
	}
	if p.snapshot.Revision <= 1 {
		return r, errors.New("decision witness requires a prior durable config revision")
	}
	cmd.ExpectedConfigRevision = p.snapshot.Revision - 1
	staleAuth, err := newMessageAuthority(p, intent, coord, true)
	if err != nil {
		return r, err
	}
	admission, err := p.store.NewWorkDispatch(producer, p.endpoint, cmd)
	if err != nil {
		staleAuth.Close()
		return r, err
	}
	defer staleAuth.Close()
	before, err := readDurableCounts(ctx, p.ledger)
	if err != nil {
		return r, err
	}
	refusalResult, sendErr := staleAuth.SendWork(ctx, admission, decisionRefusalSink{})
	staleAuth.Close()
	if sendErr == nil {
		return r, errors.New("decision witness sink failure was not observed")
	}
	if refusalResult.Replayed || refusalResult.Accepted.State != seam.AcceptanceRejected || refusalResult.Accepted.Error == nil {
		return r, errors.New("decision witness did not receive a fresh route/config refusal")
	}
	if refusalResult.Accepted.Error.Code != seam.CodeConfigStale || refusalResult.Accepted.Error.UnderlyingCause.Type != "revision_changed" {
		return r, errors.New("decision witness missed the actual stale configuration fence")
	}
	decision, err := p.store.ReadWorkAdmissionDecision(ctx, producer, cmd.WorkOriginID, cmd.CommandID)
	if err != nil {
		return r, err
	}
	if sendErr.Error() != "message: emit work refusal accepted: decision witness sink failure" {
		return r, fmt.Errorf("decision witness sink failure changed: %v", sendErr)
	}
	if !reflect.DeepEqual(decision.Observation, refusalResult.Accepted) {
		return r, errors.New("decision observation changed before readback")
	}
	afterRefusal, err := readDurableCounts(ctx, p.ledger)
	if err != nil {
		return r, err
	}
	if afterRefusal.Decisions != before.Decisions+1 || afterRefusal.DispatchIntents != before.DispatchIntents || afterRefusal.ProviderAttempts != before.ProviderAttempts || afterRefusal.UsageAttempts != before.UsageAttempts || afterRefusal.Invocations != before.Invocations || afterRefusal.Frames != before.Frames {
		return r, fmt.Errorf("refusal produced unexpected durable effects: before=%+v after=%+v", before, afterRefusal)
	}
	exactReplay, err := replayDecision(ctx, p, producer, intent, coord, cmd, decision.Observation)
	if err != nil {
		return r, err
	}
	changedConflict, err := changedDecisionConflict(ctx, p, producer, intent, coord, cmd)
	if err != nil {
		return r, err
	}
	beforePositive, err := readDurableCounts(ctx, p.ledger)
	if err != nil {
		return r, err
	}
	if beforePositive != afterRefusal {
		return r, fmt.Errorf("replay changed durable counts before positive command: before=%+v after=%+v", afterRefusal, beforePositive)
	}
	normalAuth, err := newMessageAuthority(p, intent, coord, true)
	if err != nil {
		return r, err
	}
	positiveCmd := cmd
	positiveCmd.CommandID = seam.NewOpaqueID()
	positiveCmd.ExpectedConfigRevision = p.snapshot.Revision
	positiveAdmission, err := p.store.NewWorkDispatch(producer, p.endpoint, positiveCmd)
	if err != nil {
		normalAuth.Close()
		return r, err
	}
	positive, err := normalAuth.SendWork(ctx, positiveAdmission, &sink{})
	if err != nil {
		normalAuth.Close()
		return r, err
	}
	if positive.Replayed || positive.Accepted.State != seam.AcceptanceAccepted {
		normalAuth.Close()
		return r, errors.New("decision witness new command was not admitted after restoring qualification")
	}
	invocation, _, err := waitInvocation(ctx, p.ledger, p.store, producer, positiveCmd.WorkOriginID, normalAuth, false, positive.Accepted.OperationID)
	normalAuth.Close()
	if err != nil {
		return r, err
	}
	if invocation.Result == nil || invocation.Result.Outcome != seam.OutcomeCompleted || !responseContains(invocation, "DECISION_WITNESS_OK") {
		return r, errors.New("decision witness positive native completion was not observed")
	}
	positiveSaved := savedDispatch{Kind: "decision-positive", OriginID: positiveCmd.WorkOriginID, OperationID: invocation.Accepted.OperationID, AcceptanceReceipt: positive.Accepted.ReceiptID, TerminalState: invocation.State, Command: positiveCmd, TerminalOutcome: invocation.Result.Outcome}
	if err := enrichDispatch(ctx, p, &positiveSaved, invocation); err != nil {
		return r, err
	}
	after, err := readDurableCounts(ctx, p.ledger)
	if err != nil {
		return r, err
	}
	if after.Decisions != before.Decisions+1 || after.Invocations != before.Invocations+1 {
		return r, fmt.Errorf("decision witness counts unexpected: before=%+v after=%+v", before, after)
	}
	postReplay, err := replayDecision(ctx, p, producer, intent, coord, cmd, decision.Observation)
	if err != nil {
		return r, err
	}
	summary := decisionReceiptFor(&decision)
	summary.ExactReplay, summary.ChangedReplayConflict = exactReplay, changedConflict
	summary.SinkFailureRetained = true
	summary.PostPositiveReplay = postReplay
	summary.PositiveCommandID, summary.PositiveOperationID, summary.PositiveReceiptID = positiveCmd.CommandID, positive.Accepted.OperationID, positive.Accepted.ReceiptID
	summary.CountsBefore, summary.CountsAfter = &before, &after
	summary.CountsAfterRefusal = &afterRefusal
	r.AdmissionDecision = summary
	r.Dispatches = []savedDispatch{positiveSaved}
	r.CountsBefore, r.CountsAfter = &before, &after
	producerID := seam.WorkProducerIdentity{Kind: "conversation.new.receipt", ResourceID: parent.ReceiptID, PrincipalID: p.endpoint.PrincipalID, StandingAgentID: parent.Conversation.StandingAgentID, ConversationID: parent.Conversation.ConversationID}
	state := savedState{Schema: stateSchema, LedgerIdentity: p.ledger.Identity(), Parent: parent, Producer: producerID, ProducerRevision: parent.CatalogRevision, Binding: intent, BindingCoordinate: coord, ConfigRevision: p.snapshot.Revision, Decision: &decision, DecisionPositive: &positiveSaved, DecisionSinkFailure: true, DecisionPostPositive: postReplay}
	if err := writeJSON(filepath.Join(f.root, stateName), state); err != nil {
		return r, err
	}
	r.Outcome = "durable refusal replayed without effects and new command completed"
	return r, nil
}
