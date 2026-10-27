package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readSelectionTx returns the GUI's saved selection for the principal. It lives
// in this process only; the revision is an in-memory compare-and-set counter.
func readSelectionTx(_ context.Context, _ catalogReader, principal seam.OpaqueID) (seam.ConversationSelection, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	return live.selections[principal], nil
}

func (s *Store) ReadConversationSelection(ctx context.Context, endpoint seam.SurfaceEndpoint) (seam.ConversationSelection, error) {
	if err := requireEndpointTx(ctx, nil, endpoint); err != nil {
		return seam.ConversationSelection{}, err
	}
	return readSelectionTx(ctx, nil, endpoint.PrincipalID)
}

func (s *Store) SetConversationSelection(ctx context.Context, command seam.ConversationSelectionCommand) (result seam.ConversationSelectionMutation, err error) {
	defer func() {
		if err != nil {
			s.log.Warn("conversation selection refused", "module", "conversation", "command_id", command.CommandID, "endpoint_id", command.Endpoint.EndpointID, "conversation_id", command.ConversationID, "cause", err.Error())
			return
		}
		s.log.Info("conversation selection observed", "module", "conversation", "command_id", command.CommandID, "endpoint_id", command.Endpoint.EndpointID, "conversation_id", command.ConversationID, "selection_revision", result.Selection.Revision)
	}()
	if command.ConversationID == "" {
		return result, catalogError(seam.CodeConversationMissing, "conversation_missing", "A saved selection requires an exact conversation.")
	}
	if command.CommandID == "" {
		return result, catalogError(seam.CodeConversationActionConflict, "command_missing", "A conversation selection requires a command identity.")
	}
	if err = requireEndpointTx(ctx, nil, command.Endpoint); err != nil {
		return result, err
	}
	attachment, err := validateAttachmentTx(ctx, nil, seam.AttachmentCoordinate{Endpoint: command.Endpoint, AttachmentID: command.AttachmentID,
		AttachmentRevision: command.ExpectedAttachmentRevision, ConversationID: command.ConversationID})
	if err != nil {
		return result, err
	}
	if _, err = coordinateTx(ctx, nil, attachment.ConversationID); err != nil {
		return result, err
	}
	live.mu.Lock()
	defer live.mu.Unlock()
	current := live.selections[command.Endpoint.PrincipalID]
	if current.Revision != command.ExpectedSelectionRevision {
		return result, catalogError(seam.CodeConversationActionConflict, "selection_revision_mismatch", "The saved conversation selection changed; refresh it before selecting again.")
	}
	now := time.Now().UTC()
	id := command.ConversationID
	selection := seam.ConversationSelection{ConversationID: &id, Revision: current.Revision + 1, UpdatedAt: &now}
	live.selections[command.Endpoint.PrincipalID] = selection
	return seam.ConversationSelectionMutation{CommandID: command.CommandID, OperationID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(),
		Action: "conversation-selection-set", CreatedAt: now, Selection: selection}, nil
}

var _ seam.ConversationSelectionStore = (*Store)(nil)
