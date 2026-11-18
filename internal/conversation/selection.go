package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readSelection returns the saved selection for a host-owned endpoint ID.
// Selection and its monotonic revision live only in this process.
func readSelection(_ context.Context, endpointID seam.OpaqueID) (seam.ConversationSelection, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	return live.selections[endpointID], nil
}

func (s *Store) ReadConversationSelection(ctx context.Context, endpoint seam.SurfaceEndpoint) (seam.ConversationSelection, error) {
	live.mu.Lock()
	selection, err := selectionForEndpointLocked(ctx, endpoint)
	live.mu.Unlock()
	if err != nil {
		s.log.Warn("conversation selection read refused", "module", "conversation", "endpoint_id", endpoint.EndpointID, "cause", err.Error())
	}
	return selection, err
}

func (s *Store) SetConversationSelection(ctx context.Context, command seam.ConversationSelectionCommand) (result seam.ConversationSelectionMutation, err error) {
	defer func() {
		if err != nil {
			s.log.Warn("conversation selection refused", "module", "conversation", "endpoint_id", command.Endpoint.EndpointID, "conversation_id", command.ConversationID, "cause", err.Error())
			return
		}
		s.log.Info("conversation selection observed", "module", "conversation", "endpoint_id", command.Endpoint.EndpointID, "conversation_id", command.ConversationID, "selection_revision", result.Selection.Revision)
	}()
	if command.ConversationID == "" {
		return result, catalogError(seam.CodeConversationMissing, "conversation_missing", "A saved selection requires an exact conversation.")
	}
	if _, err = readCoordinate(ctx, command.ConversationID); err != nil {
		return result, err
	}
	live.mu.Lock()
	defer live.mu.Unlock()
	current, err := selectionForEndpointLocked(ctx, command.Endpoint)
	if err != nil {
		return result, err
	}
	now := time.Now().UTC()
	id := command.ConversationID
	selection := seam.ConversationSelection{ConversationID: &id, Revision: current.Revision + 1, UpdatedAt: &now}
	live.selections[command.Endpoint.EndpointID] = selection
	return seam.ConversationSelectionMutation{Selection: selection}, nil
}

// selectionForEndpointLocked qualifies the full registered endpoint while
// holding live.mu, so closure cannot race the selection read or mutation.
func selectionForEndpointLocked(ctx context.Context, endpoint seam.SurfaceEndpoint) (seam.ConversationSelection, error) {
	if err := ctx.Err(); err != nil {
		return seam.ConversationSelection{}, err
	}
	registered := live.endpoints[endpoint.EndpointID]
	if registered == nil || registered.closed || registered.closing || registered.endpoint != endpoint || endpoint.PrincipalID == "" {
		return seam.ConversationSelection{}, catalogError(seam.CodeAttachmentStale, "endpoint_unavailable_or_mismatched", "The selection requires an open, matching host endpoint.")
	}
	return live.selections[endpoint.EndpointID], nil
}

var _ seam.ConversationSelectionStore = (*Store)(nil)
