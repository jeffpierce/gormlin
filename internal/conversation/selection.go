package conversation

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func readSelectionTx(ctx context.Context, q catalogReader, principal seam.OpaqueID) (seam.ConversationSelection, error) {
	var out seam.ConversationSelection
	var conversationID, updatedAt sql.NullString
	err := q.QueryRow(ctx, `SELECT conversation_id,revision,updated_at FROM principal_conversation_selection WHERE principal_id=?`, string(principal)).Scan(&conversationID, &out.Revision, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if conversationID.Valid {
		id := seam.OpaqueID(conversationID.String)
		out.ConversationID = &id
	}
	if updatedAt.Valid {
		value, parseErr := time.Parse(time.RFC3339Nano, updatedAt.String)
		if parseErr != nil {
			return out, parseErr
		}
		out.UpdatedAt = &value
	}
	return out, nil
}

func (s *Store) ReadConversationSelection(ctx context.Context, endpoint seam.SurfaceEndpoint) (seam.ConversationSelection, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.ConversationSelection{}, err
	}
	defer tx.Close()
	if err = requireEndpointTx(ctx, tx, endpoint); err != nil {
		return seam.ConversationSelection{}, err
	}
	return readSelectionTx(ctx, tx, endpoint.PrincipalID)
}

func (s *Store) SetConversationSelection(ctx context.Context, command seam.ConversationSelectionCommand) (seam.ConversationSelectionMutation, error) {
	if command.ConversationID == "" {
		return seam.ConversationSelectionMutation{}, catalogError(seam.CodeConversationMissing, "conversation_missing", "A saved selection requires an exact conversation.")
	}
	return s.selectionAction(ctx, command, func(ctx context.Context, tx *ledger.WriteTx, result *seam.ConversationSelectionMutation) error {
		attachment, err := validateAttachmentTx(ctx, tx, seam.AttachmentCoordinate{Endpoint: command.Endpoint, AttachmentID: command.AttachmentID,
			AttachmentRevision: command.ExpectedAttachmentRevision, ConversationID: command.ConversationID})
		if err != nil {
			return err
		}
		if _, err = coordinateTx(ctx, tx, attachment.ConversationID); err != nil {
			return err
		}
		current, err := readSelectionTx(ctx, tx, command.Endpoint.PrincipalID)
		if err != nil {
			return err
		}
		if current.Revision != command.ExpectedSelectionRevision {
			return catalogError(seam.CodeConversationActionConflict, "selection_revision_mismatch", "The saved conversation selection changed; refresh it before selecting again.")
		}
		now := time.Now().UTC()
		id := command.ConversationID
		result.Selection = seam.ConversationSelection{ConversationID: &id, Revision: current.Revision + 1, UpdatedAt: &now}
		_, err = tx.Exec(ctx, `INSERT INTO principal_conversation_selection(principal_id,conversation_id,revision,updated_at)
			VALUES(?,?,?,?) ON CONFLICT(principal_id) DO UPDATE SET conversation_id=excluded.conversation_id,revision=excluded.revision,updated_at=excluded.updated_at`,
			string(command.Endpoint.PrincipalID), string(command.ConversationID), result.Selection.Revision, now.Format(time.RFC3339Nano))
		return err
	})
}

var _ seam.ConversationSelectionStore = (*Store)(nil)
