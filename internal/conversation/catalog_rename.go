package conversation

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// RenameConversation changes only the shared catalog title. The title is a
// fact line in the conversation's transcript (last line wins).
func (s *Store) RenameConversation(ctx context.Context, cmd seam.RenameConversationCommand) (seam.ConversationMutation, error) {
	return s.catalogAction(ctx, "rename", cmd.CatalogActionOwner, cmd, func(ctx context.Context, tx *ledger.WriteTx, result *seam.ConversationMutation) error {
		title := strings.TrimSpace(cmd.Title)
		if title == "" || !utf8.ValidString(title) || utf8.RuneCountInString(title) > 200 || strings.IndexFunc(title, unicode.IsControl) >= 0 {
			return catalogError(seam.CodeProtocolUnqualified, "title_invalid", "Conversation title must be one line of text, 1–200 characters long.")
		}
		coordinate, err := coordinateTx(ctx, tx, cmd.ConversationID)
		if err != nil {
			return err
		}
		facts, err := readConversationFacts(ctx, cmd.ConversationID)
		if err != nil {
			return err
		}
		result.Conversation = coordinate
		if facts.Title == title && facts.TitleSource == "manual" {
			return nil
		}
		updated, err := setManualTitleTx(ctx, tx, cmd.ConversationID, facts.MetadataRevision, title)
		if err != nil {
			return err
		}
		if !updated {
			return catalogError(seam.CodeCatalogStale, "metadata_revision_mismatch", "The conversation title changed; refresh the list before renaming it.")
		}
		return bumpCatalogRevisionTx(ctx, tx)
	})
}
