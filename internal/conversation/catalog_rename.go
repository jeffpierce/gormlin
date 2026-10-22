package conversation

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// RenameConversation changes only the shared catalog title. The command uses
// the same endpoint, command identity, replay, and receipt path as New/Promote.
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
		var current string
		var revision int64
		err = tx.QueryRow(ctx, `SELECT title,metadata_revision FROM conversation_metadata WHERE conversation_id=?`, string(cmd.ConversationID)).Scan(&current, &revision)
		if errors.Is(err, sql.ErrNoRows) {
			return catalogError(seam.CodeConversationMissing, "metadata_missing", "Conversation metadata is unavailable.")
		}
		if err != nil {
			return err
		}
		result.Conversation = coordinate
		var source string
		if err = tx.QueryRow(ctx, `SELECT title_source FROM conversation_metadata WHERE conversation_id=?`, string(cmd.ConversationID)).Scan(&source); err != nil {
			return err
		}
		if current == title && source == "manual" {
			return nil
		}
		updated, err := setManualTitleTx(ctx, tx, cmd.ConversationID, revision, title)
		if err != nil {
			return err
		}
		if !updated {
			return catalogError(seam.CodeCatalogStale, "metadata_revision_mismatch", "The conversation title changed; refresh the list before renaming it.")
		}
		return bumpCatalogRevisionTx(ctx, tx)
	})
}
