package conversation

import (
	"context"
	"path/filepath"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ValidateWorkspaceSelectionTx fences a GUI workspace observation in the
// caller's writer. An already accepted caller snapshot is historical evidence
// and must not be compared with today's mutable parent selector.
func (s *Store) ValidateWorkspaceSelectionTx(ctx context.Context, tx *ledger.WriteTx, selection seam.AcceptedWorkspace) error {
	if s == nil || tx == nil || !tx.BelongsTo(s.ledger) {
		return admissionProtocol("workspace_transaction", "Workspace inheritance requires the conversation ledger writer.")
	}
	return fenceAcceptedWorkspaceTx(ctx, tx, seam.SendCommand{ConversationID: selection.ConversationID}, seam.Accepted{Workspace: &selection})
}

// InheritChildWorkspaceTx seeds only a fresh producer-owned child's existing
// selector. It never copies the parent's selector or reads General/boot again.
// Filesystem availability remains normal message admission's observation.
func (s *Store) InheritChildWorkspaceTx(ctx context.Context, tx *ledger.WriteTx, producer *WorkProducer, originID seam.OpaqueID, frozen seam.AcceptedWorkspace) error {
	if s == nil || tx == nil || !tx.BelongsTo(s.ledger) {
		return admissionProtocol("workspace_transaction", "Workspace inheritance requires the conversation ledger writer.")
	}
	if err := producer.validFor(s); err != nil {
		return err
	}
	evidence, err := s.childOriginEvidenceTx(ctx, tx, producer, originID)
	if err != nil {
		return err
	}
	if err = producer.validator(ctx, tx, producer.identity, evidence.Receipt.ProducerRevision); err != nil {
		return err
	}
	if frozen.Path == "" {
		return nil // No actual root was recorded; an empty selector would inherit a later default.
	}
	if !filepath.IsAbs(frozen.Path) || !utf8.ValidString(frozen.Path) || utf8.RuneCountInString(frozen.Path) > 32767 {
		return admissionProtocol("workspace_inheritance_path", "The recorded workspace path is invalid.")
	}
	child := evidence.Receipt.Child.ConversationID
	current, err := readWorkspaceTx(ctx, tx, child)
	if err != nil {
		return err
	}
	var invocations int
	if err = tx.QueryRow(ctx, "SELECT count(*) FROM work_invocations WHERE work_origin_id=?", originID).Scan(&invocations); err != nil {
		return err
	}
	if current.Revision != 0 || invocations != 0 {
		return admissionConflict("workspace_child_not_fresh", "Workspace inheritance cannot replace an existing child selection or accepted invocation.")
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_workspaces(conversation_id,workspace_revision,path,updated_at) VALUES(?,1,?,?)`, child, frozen.Path, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}
