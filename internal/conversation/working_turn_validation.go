package conversation

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func verifyFreshDeliveryUsage(ctx context.Context, target seam.LiveControlTarget, deliveryID seam.OpaqueID) error {
	if err := verifyWorkingUsage(ctx, target, deliveryID); err != nil {
		return err
	}
	source, _, err := readTargetUsage(ctx, target.UsageAttemptID, target.OperationID)
	if err != nil {
		return err
	}
	delivery, _, err := readTargetUsage(ctx, deliveryID, target.OperationID)
	if err != nil {
		return err
	}
	// Order is the dispatch ordinal, a sequence; admission times are display only (a clock step must not
	// refuse a Steer).
	later := delivery.AttemptID != source.AttemptID && delivery.DispatchOrdinal > source.DispatchOrdinal
	slog.Debug("steer delivery attempt order", "module", "conversation", "operation_id", target.OperationID,
		"source_attempt_id", source.AttemptID, "source_dispatch_ordinal", source.DispatchOrdinal,
		"delivery_attempt_id", delivery.AttemptID, "delivery_dispatch_ordinal", delivery.DispatchOrdinal, "later", later)
	if !later {
		return admissionConflict("working_turn_delivery_usage", "The queued Steer delivery is not a later fresh usage attempt.")
	}
	if delivery.CommandID != target.AcceptedCommandID || delivery.MessageID != target.MessageID ||
		delivery.MessageGeneration != target.MessageGeneration || delivery.ConversationID != target.Conversation.ConversationID ||
		delivery.StandingAgentID != target.Conversation.StandingAgentID || delivery.SelectedBinding != target.Binding ||
		delivery.CredentialReferenceID != target.CredentialReferenceID || delivery.CredentialGeneration != target.CredentialGeneration ||
		delivery.CredentialSource != target.CredentialSource || delivery.ConfigRevision.String() != target.ConfigRevision.String() {
		slog.Info("conversation.working_turn.scope_mismatch", "receipt", true, "module", "conversation",
			"operation_id", target.OperationID, "usage_attempt_id", deliveryID, "cause_type", "delivery_usage_scope_changed")
	}
	return nil
}

func validateWorkingTurnControlText(ctx context.Context, target seam.LiveControlTarget, turn seam.WorkingTurn) error {
	if len(turn.ControlLinks) != 1 {
		return admissionProtocol("working_turn_control_count", "A correction working turn must contain exactly one control receipt link.")
	}
	link := turn.ControlLinks[0]
	_, err := loadLiveControl(seam.LiveControlActor{PrincipalID: target.PrincipalID}, link.CommandID)
	if errors.Is(err, errNotFound) {
		return admissionProtocol("working_turn_control_missing", "The working-turn control receipt is unavailable.")
	}
	if err != nil {
		return err
	}
	return nil
}
