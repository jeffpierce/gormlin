package conversation

import (
	"context"
	"database/sql"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func validateDecisionObservation(command seam.WorkDispatchCommand, parent seam.OpaqueID, a seam.Accepted, outcome seam.Outcome) error {
	fail := func() error {
		return admissionProtocol("decision_association", "The work refusal does not match its durable command and origin.")
	}
	switch outcome {
	case seam.OutcomeFailed, seam.OutcomeCancelled, seam.OutcomeHeld, seam.OutcomeUncertain:
	default:
		return fail()
	}
	switch a.State {
	case seam.AcceptanceRejected:
		if a.Error == nil || a.Error.Code == "" || a.Hold != nil {
			return fail()
		}
	case seam.AcceptanceHeld:
		if a.Hold == nil || outcome != seam.OutcomeHeld {
			return fail()
		}
	default:
		return fail()
	}
	for _, id := range []seam.OpaqueID{a.OperationID, a.TraceID, a.MessageID, a.Causal.CausalID} {
		if !boundedIdentity(string(id), 512) {
			return fail()
		}
	}
	target := command.Target
	if a.SchemaVersion != seam.SchemaAccepted || a.CreatedAt.IsZero() || a.CommandID != command.CommandID || a.StandingAgentID != target.StandingAgentID ||
		a.ConversationID != target.ConversationID || a.ConversationHeadID != target.HeadID || a.ExpectedConversationGeneration != target.Generation ||
		a.MessageGeneration != seam.FirstMessageGeneration || a.ReceiptID != "" || a.Input != nil || a.ProviderSnapshot != nil || a.Delivery != nil ||
		!reflect.DeepEqual(a.SelectedBinding, seam.BindingCoordinate{}) ||
		a.Causal.CommandID != command.CommandID || a.Causal.ConversationID != target.ConversationID || a.Causal.ConversationHeadID != target.HeadID ||
		a.Causal.MessageID != a.MessageID || a.Causal.MessageGeneration != a.MessageGeneration ||
		a.Causal.ParentOperationID == nil || *a.Causal.ParentOperationID != parent {
		return fail()
	}
	return nil
}

func validateDecisionCommand(actual, expected seam.SendCommand, a seam.Accepted, outcome seam.Outcome, command seam.WorkDispatchCommand) error {
	envelope := actual.Envelope
	actual.Envelope = seam.Envelope{}
	expected.Envelope = seam.Envelope{}
	if !reflect.DeepEqual(actual, expected) {
		return admissionProtocol("decision_payload_mismatch", "The decision command differs from its immutable prepared work.")
	}
	if actual.Origin == nil || actual.Origin.Work == nil || envelope.OperationID != a.OperationID || envelope.TraceID != a.TraceID ||
		envelope.Causal.CausalID != a.Causal.CausalID || envelope.Causal.ParentOperationID == nil || *envelope.Causal.ParentOperationID != actual.Origin.Work.OriginOperationID ||
		a.MessageID != actual.MessageID {
		return admissionProtocol("decision_envelope_mismatch", "The refusal envelope differs from the MessageAuthority command.")
	}
	return validateDecisionObservation(command, actual.Origin.Work.OriginOperationID, a, outcome)
}

func decisionCommandCollision(ctx context.Context, q catalogReader, commandID, originID seam.OpaqueID) error {
	var owner string
	err := q.QueryRow(ctx, `SELECT work_origin_id FROM work_dispatch_decisions WHERE command_id=?`, commandID).Scan(&owner)
	if err == nil {
		return admissionConflict("command_already_decided", "This command identity already has a saved decision.")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	err = q.QueryRow(ctx, `SELECT operation_id FROM dispatch_intents WHERE command_id=? UNION ALL SELECT operation_id FROM operations WHERE command_id=? UNION ALL SELECT operation_id FROM conversation_actions WHERE command_id=? UNION ALL SELECT operation_id FROM child_stop_intents WHERE command_id=? UNION ALL SELECT command_id FROM work_execution_plans WHERE command_id=? AND work_origin_id<>? LIMIT 1`, commandID, commandID, commandID, commandID, commandID, originID).Scan(&owner)
	if err == nil {
		return admissionConflict("command_already_used", "This command identity already belongs to a durable action.")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return nil
}
