package conversation

import (
	"context"
	"path/filepath"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ValidateWorkspaceSelectionTx fences a GUI workspace observation in the
// caller's writer. An already accepted caller snapshot is historical evidence
// and must not be compared with today's mutable parent selector.
func (s *Store) ValidateWorkspaceSelectionTx(ctx context.Context, _ *ledger.WriteTx, selection seam.AcceptedWorkspace) error {
	if s == nil || s.ledger == nil {
		return admissionProtocol("workspace_store", "Workspace inheritance requires the conversation store.")
	}
	return fenceAcceptedWorkspaceTx(ctx, nil, seam.SendCommand{ConversationID: selection.ConversationID}, seam.Accepted{Workspace: &selection})
}

// InheritChildWorkspaceTx seeds only a fresh producer-owned child's existing
// selector. It never copies the parent's selector or reads General/boot again.
// Filesystem availability remains normal message admission's observation.
func (s *Store) InheritChildWorkspaceTx(ctx context.Context, _ *ledger.WriteTx, producer *WorkProducer, originID seam.OpaqueID, frozen seam.AcceptedWorkspace) error {
	if s == nil || s.ledger == nil {
		return admissionProtocol("workspace_store", "Workspace inheritance requires the conversation store.")
	}
	if err := producer.validFor(s); err != nil {
		return err
	}
	evidence, err := s.childOriginEvidenceTx(ctx, nil, producer, originID)
	if err != nil {
		return err
	}
	if err = producer.validator(ctx, nil, producer.identity, evidence.Receipt.ProducerRevision); err != nil {
		return err
	}
	if frozen.Path == "" {
		return nil // No actual root was recorded; an empty selector would inherit a later default.
	}
	if !filepath.IsAbs(frozen.Path) || !utf8.ValidString(frozen.Path) || utf8.RuneCountInString(frozen.Path) > 32767 {
		return admissionProtocol("workspace_inheritance_path", "The recorded workspace path is invalid.")
	}
	child := evidence.Receipt.Child.ConversationID
	current, err := readWorkspaceTx(ctx, nil, child)
	if err != nil {
		return err
	}
	key, err := producerKey(producer.identity)
	if err != nil {
		return err
	}
	_, invocationErr := readWorkInvocationTx(ctx, nil, key, originID)
	if invocationErr == nil || !isWorkInvocationMissing(invocationErr) {
		if invocationErr == nil {
			return admissionConflict("workspace_child_not_fresh", "Workspace inheritance cannot replace an existing child selection or accepted invocation.")
		}
		return invocationErr
	}
	if current.Revision != 0 {
		return admissionConflict("workspace_child_not_fresh", "Workspace inheritance cannot replace an existing child selection or accepted invocation.")
	}
	return joinSetChildWorkspace(ctx, child, frozen.Path)
}
