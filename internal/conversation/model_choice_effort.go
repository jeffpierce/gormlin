package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ReadConversationEffortOverride(ctx context.Context, endpoint seam.SurfaceEndpoint, id seam.OpaqueID) (string, error) {
	if _, err := readCoordinate(ctx, id); err != nil {
		return "", err
	}
	return conversationEffortOverride(ctx, id)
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
	qualify := func() error {
		return validateChoiceAttachment(ctx, cmd.AttachmentID, cmd.AttachmentRevision, cmd.Endpoint, cmd.ConversationID)
	}
	if err = qualify(); err != nil {
		return result, err
	}
	if _, err = readCoordinate(ctx, cmd.ConversationID); err != nil {
		return result, err
	}
	_, next, _, err := mutateConversationChoiceQualified(ctx, cmd.ConversationID, qualify, func(prior liveModelChoice, _ bool) (liveModelChoice, bool) {
		prior.effort = cmd.Effort
		return prior, true
	})
	if err != nil {
		return result, err
	}
	result.Source = "none"
	if next.route != nil && next.route.SelectionComplete() {
		result.RouteModel, result.Source = next.route, "saved"
	}
	result.ConversationID, result.Effort, result.EffortOverride, result.Revision = cmd.ConversationID, cmd.Effort, cmd.Effort, next.revision
	result.WindowChoice = next.window
	s.log.Info("conversation.model_choice.effort", "module", "conversation", "command_id", cmd.CommandID,
		"conversation_id", cmd.ConversationID, "revision", result.Revision, "source", "chat", "inherits", cmd.Effort == "")
	return result, nil
}

var _ seam.ConversationModelChoiceStore = (*Store)(nil)
