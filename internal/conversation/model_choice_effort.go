package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ReadConversationEffortOverride(ctx context.Context, endpoint seam.SurfaceEndpoint, id seam.OpaqueID) (string, error) {
	if err := requireEndpointTx(ctx, nil, endpoint); err != nil {
		return "", err
	}
	if _, err := coordinateTx(ctx, nil, id); err != nil {
		return "", err
	}
	return conversationEffortOverrideTx(ctx, nil, id)
}

// SetConversationModelEffort updates the effort tier on the conversation's
// model-choice fact line, keeping its route.
func (s *Store) SetConversationModelEffort(ctx context.Context, cmd seam.SetConversationModelEffortCommand) (result seam.ConversationModelChoice, err error) {
	if cmd.Effort != "" && !seam.ValidReasoningEffort(cmd.Effort) {
		return result, catalogError(seam.CodeConfigInvalid, "model_choice_effort_invalid", "Choose a valid native effort token or inherit the agent and Admin defaults.")
	}
	if cmd.CommandID == "" {
		return result, catalogError(seam.CodeConversationActionConflict, "command_missing", "A model choice requires a command identity.")
	}
	if _, err = validateAttachmentTx(ctx, nil, seam.AttachmentCoordinate{Endpoint: cmd.Endpoint, AttachmentID: cmd.AttachmentID,
		AttachmentRevision: cmd.ExpectedAttachmentRevision, ConversationID: cmd.ConversationID}); err != nil {
		return result, err
	}
	if _, err = coordinateTx(ctx, nil, cmd.ConversationID); err != nil {
		return result, err
	}
	prior, _, err := loadConversationChoice(ctx, cmd.ConversationID)
	if err != nil {
		return result, err
	}
	next := liveModelChoice{route: prior.route, effort: cmd.Effort, revision: prior.revision + 1}
	if err = storeConversationChoice(ctx, cmd.ConversationID, next); err != nil {
		return result, err
	}
	result.Source = "none"
	if next.route != nil && next.route.SelectionComplete() {
		result.RouteModel, result.Source = next.route, "saved"
	}
	result.ConversationID, result.Effort, result.EffortOverride, result.Revision = cmd.ConversationID, cmd.Effort, cmd.Effort, next.revision
	s.log.Info("conversation.model_choice.effort", "module", "conversation", "command_id", cmd.CommandID,
		"conversation_id", cmd.ConversationID, "revision", result.Revision, "source", "chat", "inherits", cmd.Effort == "")
	return result, nil
}

var _ seam.ConversationModelChoiceStore = (*Store)(nil)
