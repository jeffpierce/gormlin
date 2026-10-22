package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
	"reflect"
	"strings"
)

func triggerSQL(ctx context.Context, p *profile, statement string) error {
	tx, err := p.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(ctx, statement); err != nil {
		return err
	}
	return tx.Commit()
}
func rollbackControl(ctx context.Context, p *profile, auth *message.Authority, producer *conversation.WorkProducer, admission seam.WorkDispatchAdmission) (decision *seam.WorkAdmissionDecision, err error) {
	cmd, prior, err := admission.Prepare(ctx)
	if err != nil {
		return nil, err
	}
	if prior != nil || cmd.Origin == nil || cmd.Origin.Work == nil {
		return nil, errors.New("workcanary: rollback requires a fresh qualified work command")
	}
	before, err := readDurableCounts(ctx, p.ledger)
	if err != nil {
		return nil, err
	}
	if err = triggerSQL(ctx, p, "CREATE TRIGGER workcanary_invocation_rollback BEFORE INSERT ON work_invocations BEGIN SELECT RAISE(ABORT,'workcanary invocation rollback'); END"); err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, triggerSQL(ctx, p, "DROP TRIGGER workcanary_invocation_rollback")) }()
	result, sendErr := auth.SendWork(ctx, admission, &sink{})
	if sendErr != nil {
		return nil, sendErr
	}
	if result.Replayed || result.Accepted.State != seam.AcceptanceRejected || result.Accepted.Error == nil {
		return nil, fmt.Errorf("rollback control did not produce a fresh refusal: replayed=%v state=%s", result.Replayed, result.Accepted.State)
	}
	gotDecision, err := p.store.ReadWorkAdmissionDecision(ctx, producer, cmd.Origin.Work.WorkOriginID, cmd.CommandID)
	if err != nil {
		return nil, err
	}
	decision = &gotDecision
	if !strings.Contains(result.Accepted.Error.UnderlyingCause.Message, "workcanary invocation rollback") {
		return nil, errors.New("rollback control did not hit the exact injected refusal")
	}
	if !reflect.DeepEqual(decision.Observation, result.Accepted) {
		return nil, errors.New("rollback decision observation changed after readback")
	}
	if decision.DecisionID == "" || decision.ReceiptID == "" || decision.WorkOriginID != cmd.Origin.Work.WorkOriginID || decision.Command.CommandID != cmd.CommandID || decision.Observation.State != seam.AcceptanceRejected || decision.Outcome == seam.OutcomeCompleted {
		return nil, errors.New("rollback control decision is not a bounded refusal")
	}
	after, err := readDurableCounts(ctx, p.ledger)
	if err != nil {
		return nil, err
	}
	if after.Decisions != before.Decisions+1 || after.DispatchIntents != before.DispatchIntents || after.ProviderAttempts != before.ProviderAttempts || after.UsageAttempts != before.UsageAttempts || after.Invocations != before.Invocations || after.Frames != before.Frames {
		return nil, fmt.Errorf("rollback decision changed unexpected durable counts: before=%+v after=%+v", before, after)
	}
	return decision, nil
}
func enrichDispatch(ctx context.Context, p *profile, saved *savedDispatch, inv seam.WorkInvocation) error {
	saved.InvocationID = inv.InvocationID
	if inv.Accepted.ProviderSnapshot == nil {
		return errors.New("real runtime acceptance lacks credential snapshot")
	}
	saved.CredentialReferenceID = inv.Accepted.ProviderSnapshot.CredentialReferenceID
	saved.CredentialGeneration = inv.Accepted.ProviderSnapshot.CredentialGeneration
	saved.RouteGeneration = inv.Accepted.SelectedBinding.RouteGeneration
	tx, err := p.ledger.BeginRead(ctx)
	if err != nil {
		return err
	}
	defer tx.Close()
	var raw string
	if err = tx.QueryRow(ctx, "SELECT count(*) FROM provider_attempts WHERE operation_id=?", inv.Accepted.OperationID).Scan(&saved.ProviderAttemptCount); err != nil {
		return err
	}
	if err = tx.QueryRow(ctx, "SELECT count(*) FROM usage_attempts WHERE operation_id=?", inv.Accepted.OperationID).Scan(&saved.UsageAttemptCount); err != nil {
		return err
	}
	if saved.ProviderAttemptCount == 0 {
		if !saved.QueuedCancellation || saved.QueueObservation == nil || inv.Result == nil || inv.Result.Outcome != seam.OutcomeCancelled || saved.UsageAttemptCount != 1 {
			return errors.New("dispatch lacks provider attempt outside observed queued cancellation")
		}
		if err = tx.QueryRow(ctx, "SELECT projection_json FROM usage_attempts WHERE operation_id=?", inv.Accepted.OperationID).Scan(&raw); err != nil {
			return err
		}
		var view seam.UsageAttemptView
		if err = json.Unmarshal([]byte(raw), &view); err != nil {
			return err
		}
		if view.Attribution.OperationID != inv.Accepted.OperationID || view.EffectAt != nil || !view.NoEffectQualified || view.FinishedAt == nil {
			return errors.New("queued cancellation lacks qualified no-effect usage settlement")
		}
		saved.NoEffectQualified = true
		return nil
	}
	if err = tx.QueryRow(ctx, "SELECT session_json FROM provider_attempts WHERE operation_id=?", inv.Accepted.OperationID).Scan(&raw); err != nil {
		return err
	}
	if err = json.Unmarshal([]byte(raw), &saved.ProviderSession); err != nil {
		return err
	}
	if saved.ProviderSession.ProviderSessionID == "" || saved.ProviderSession.ProviderTurnID == "" {
		return errors.New("native result lacks actual provider thread or turn")
	}
	return nil
}
func observeParentUnchanged(ctx context.Context, p *profile, parent seam.ConversationMutation) error {
	transcript, err := p.store.LoadTranscript(ctx, parent.Conversation.ConversationID)
	if err != nil {
		return err
	}
	if transcript.Conversation.HeadID != parent.Conversation.HeadID || transcript.Conversation.Generation != parent.Conversation.Generation || len(transcript.Entries) != 0 {
		return errors.New("child execution changed the parent transcript/head")
	}
	return nil
}
func observeWakeAndParent(ctx context.Context, p *profile, producer *conversation.WorkProducer, parent seam.ConversationMutation, wake seam.WakeAdmission, inv seam.WorkInvocation) error {
	page, err := p.store.ReadPendingWakes(ctx, parent.Conversation.StandingAgentID, parent.Conversation.ConversationID, 0, 25)
	if err != nil {
		return err
	}
	if len(page.Wakes) != 0 {
		return errors.New("admitted wake remains pending")
	}
	tx, err := p.ledger.BeginRead(ctx)
	if err != nil {
		return err
	}
	var state, operation, frame string
	err = tx.QueryRow(ctx, "SELECT p.state,p.provider_operation_id,f.frame_id FROM pending_wakes p JOIN work_origins w ON w.work_origin_id=p.work_origin_id JOIN conversation_frames f ON f.operation_id=w.operation_id AND f.event_key='work.queued' WHERE p.work_origin_id=?", wake.WorkOriginID).Scan(&state, &operation, &frame)
	closeErr := tx.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if state != "admitted" || operation != string(inv.Accepted.OperationID) || frame != string(wake.Frame.FrameID) {
		return errors.New("wake admission changed queue/frame correlation")
	}
	transcript, err := p.store.LoadTranscript(ctx, parent.Conversation.ConversationID)
	if err != nil {
		return err
	}
	if transcript.Conversation.Generation != parent.Conversation.Generation+1 || len(transcript.Entries) != 1 {
		return errors.New("parent lacks the actual completed wake turn")
	}
	return nil
}
