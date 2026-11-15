package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.ConversationWindowChoiceStore = (*Store)(nil)

// ReadConversationWindowChoice is the conversation's own choice for a model
// with a price line: "" (not chosen), "price_line" or "full". The same fact
// line as the model choice carries it, so it is read back after a restart.
func (s *Store) ReadConversationWindowChoice(ctx context.Context, endpoint seam.SurfaceEndpoint, id seam.OpaqueID) (string, error) {
	if _, err := readCoordinate(ctx, id); err != nil {
		return "", err
	}
	saved, _, err := loadConversationChoice(ctx, id)
	return saved.window, err
}

func (s *Store) ReadConversationWindowChoiceRevision(ctx context.Context, id seam.OpaqueID) (string, int64, error) {
	if _, err := readCoordinate(ctx, id); err != nil {
		return "", 0, err
	}
	saved, _, err := loadConversationChoice(ctx, id)
	return saved.window, saved.revision, err
}

// SetConversationWindowChoice changes only the window choice on the
// conversation's model-choice fact line; route and effort stay as they are.
func (s *Store) SetConversationWindowChoice(ctx context.Context, cmd seam.SetConversationWindowChoiceCommand) (result seam.ConversationModelChoice, err error) {
	if !seam.ValidWindowChoice(cmd.WindowChoice) {
		return result, catalogError(seam.CodeConfigInvalid, "window_choice_invalid", "Choose compacting at the price line, using the full window, or clear the choice.")
	}
	if cmd.CommandID == "" {
		return result, catalogError(seam.CodeConversationActionConflict, "command_missing", "A window choice requires a command identity.")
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
	prior, next, _, err := mutateConversationChoiceQualified(ctx, cmd.ConversationID, qualify, func(prior liveModelChoice, _ bool) (liveModelChoice, bool) {
		prior.window = cmd.WindowChoice
		return prior, true
	})
	if err != nil {
		return result, err
	}
	result.Source = "none"
	if next.route != nil && next.route.SelectionComplete() {
		result.RouteModel, result.Source = next.route, "saved"
	}
	result.ConversationID, result.Effort, result.EffortOverride = cmd.ConversationID, next.effort, next.effort
	result.Revision, result.WindowChoice = next.revision, next.window
	s.log.Info("conversation.window_choice.changed", "module", "conversation", "receipt", true,
		"command_id", cmd.CommandID, "conversation_id", cmd.ConversationID, "revision", next.revision,
		"old", windowChoiceName(prior.window), "new", windowChoiceName(next.window))
	return result, nil
}

// windowChoiceName spells "not chosen" so a log line never shows an empty value.
func windowChoiceName(choice string) string {
	if choice == "" {
		return "not_chosen"
	}
	return choice
}
