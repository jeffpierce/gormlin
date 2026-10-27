package conversation

import (
	"context"
	"database/sql"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func verifyFreshDeliveryUsage(ctx context.Context, _ *ledger.WriteTx, target seam.LiveControlTarget, deliveryID seam.OpaqueID) error {
	if err := verifyWorkingUsage(ctx, nil, target, deliveryID); err != nil {
		return err
	}
	source, _, err := readTargetUsage(ctx, nil, target.UsageAttemptID, target.OperationID)
	if err != nil {
		return err
	}
	delivery, _, err := readTargetUsage(ctx, nil, deliveryID, target.OperationID)
	if err != nil {
		return err
	}
	if delivery.AttemptID == source.AttemptID || delivery.DispatchOrdinal <= source.DispatchOrdinal ||
		delivery.AdmittedAt.Before(source.AdmittedAt) {
		return admissionConflict("working_turn_delivery_usage", "The queued Steer delivery is not a later fresh usage attempt.")
	}
	if delivery.CommandID != target.AcceptedCommandID ||
		delivery.MessageID != target.MessageID ||
		delivery.MessageGeneration != target.MessageGeneration ||
		delivery.ConversationID != target.Conversation.ConversationID ||
		delivery.StandingAgentID != target.Conversation.StandingAgentID ||
		delivery.SelectedBinding != target.Binding ||
		delivery.CredentialReferenceID != target.CredentialReferenceID ||
		delivery.CredentialGeneration != target.CredentialGeneration ||
		delivery.CredentialSource != target.CredentialSource ||
		delivery.ConfigRevision.String() != target.ConfigRevision.String() {
		return admissionConflict("working_turn_delivery_scope", "The queued Steer delivery attempt changed accepted usage scope.")
	}
	return nil
}

func validateWorkingTurnControlText(ctx context.Context, _ *ledger.WriteTx, target seam.LiveControlTarget, turn seam.WorkingTurn) error {
	if len(turn.ControlLinks) != 1 {
		return admissionProtocol("working_turn_control_count", "A correction working turn must contain exactly one control receipt link.")
	}
	link := turn.ControlLinks[0]
	command, err := loadLiveControlTx(ctx, nil, seam.LiveControlActor{PrincipalID: target.PrincipalID}, link.CommandID)
	if errors.Is(err, sql.ErrNoRows) {
		return admissionProtocol("working_turn_control_missing", "The working-turn control receipt is unavailable.")
	}
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(turn.Content, seam.TextContent(command.Text)) {
		return admissionConflict("working_turn_control_text", "The correction working turn does not equal its admitted Steer text.")
	}
	return nil
}
