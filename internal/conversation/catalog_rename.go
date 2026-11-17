package conversation

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RenameConversation changes only the shared catalog title. The title is a
// fact line in the conversation's transcript (last line wins).
func (s *Store) RenameConversation(ctx context.Context, cmd seam.RenameConversationCommand) (seam.ConversationMutation, error) {
	return s.catalogAction(ctx, "rename", cmd.CatalogActionOwner, cmd, func(ctx context.Context, result *seam.ConversationMutation) error {
		title := strings.TrimSpace(cmd.Title)
		if title == "" || !utf8.ValidString(title) || utf8.RuneCountInString(title) > 200 || strings.IndexFunc(title, unicode.IsControl) >= 0 {
			return catalogError(seam.CodeProtocolUnqualified, "title_invalid", "Conversation title must be one line of text, 1–200 characters long.")
		}
		coordinate, err := readCoordinate(ctx, cmd.ConversationID)
		if err != nil {
			return err
		}
		facts, err := readConversationFacts(ctx, cmd.ConversationID)
		if err != nil {
			return err
		}
		result.Conversation = coordinate
		if facts.Title == title && facts.TitleSource == "manual" {
			s.log.Info("conversation: rename applied", "module", "conversation", "command_id", cmd.CommandID,
				"conversation_id", cmd.ConversationID, "decision", "already_named", "cause", "same_manual_title")
			return nil
		}
		// The title as it is now is replaced, whatever revision the window last saw.
		if err := setManualTitle(ctx, cmd.ConversationID, title); err != nil {
			return err
		}
		return bumpCatalogRevision(ctx)
	})
}
