package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.PendingConversationTitleWriter = (*Store)(nil)

// DerivePendingConversationTitle applies a title input captured after normal
// admission (for example, a selected goal objective). It deliberately does
// not compare the captured head or generation: those are not title identity.
func (s *Store) DerivePendingConversationTitle(ctx context.Context, principal seam.OpaqueID, expected seam.ConversationCoordinate, input seam.Content) (bool, error) {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	var owner seam.OpaqueID
	if err = tx.QueryRow(ctx, `SELECT principal_id FROM conversation_principals WHERE singleton=1`).Scan(&owner); err != nil {
		return false, err
	}
	if principal == "" || owner != principal {
		return false, catalogError(seam.CodeAttachmentStale, "principal_mismatch", "The title update principal does not own this conversation.")
	}
	current, err := coordinateTx(ctx, tx, expected.ConversationID)
	if err != nil {
		return false, err
	}
	if current.StandingAgentID != expected.StandingAgentID {
		return false, catalogError(seam.CodeProtocolUnqualified, "conversation_owner_mismatch", "The title update conversation identity does not match.")
	}
	changed, err := setPendingInputTitleTx(ctx, tx, current.ConversationID, input)
	if err != nil {
		return false, err
	}
	if changed {
		if err = bumpCatalogRevisionTx(ctx, tx); err != nil {
			return false, err
		}
	}
	if err = tx.Commit(); err != nil {
		return false, fmt.Errorf("conversation: commit derived title: %w", err)
	}
	return changed, nil
}
