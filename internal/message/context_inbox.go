package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// resolveContextInbox follows committed closeouts without changing source item
// identity. A pending closeout keeps accumulating input in the original inbox.
func (a *Authority) resolveContextInbox(ctx context.Context, coord seam.AttachmentCoordinate) (seam.AttachmentCoordinate, bool, error) {
	if a.finishContextRollover == nil {
		return coord, false, nil
	}
	store, ok := a.store.(seam.ContextRolloverStore)
	if !ok {
		return coord, false, nil
	}
	seen := map[seam.OpaqueID]bool{}
	for !seen[coord.ConversationID] {
		seen[coord.ConversationID] = true
		record, err := store.ReadContextSuccessor(ctx, coord.ConversationID)
		if err != nil {
			return coord, false, err
		}
		if record.CommandID == "" {
			return coord, false, nil
		}
		if record.Successor == nil {
			return coord, true, nil
		}
		catalog, ok := a.store.(seam.ConversationCatalogStore)
		if !ok {
			return coord, false, errors.New("fresh context requires the conversation attachment owner")
		}
		predecessor := coord
		a.mu.Lock()
		cached, known := a.inboxOwners[record.Successor.ConversationID]
		a.mu.Unlock()
		if known && cached.Endpoint == coord.Endpoint {
			if _, err := catalog.ValidateAttachment(ctx, cached); err == nil {
				coord = cached
				a.transferContextInboxOwner(predecessor, coord)
				continue
			}
		}
		opened, err := catalog.ResumeConversation(ctx, seam.ResumeConversationCommand{
			CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: coord.Endpoint},
			ConversationID:     record.Successor.ConversationID})
		if err != nil {
			return coord, false, err
		}
		if opened.Attachment == nil {
			return coord, false, errors.New("fresh context attachment was not returned")
		}
		coord.ConversationID = record.Successor.ConversationID
		coord.AttachmentID, coord.AttachmentRevision = opened.Attachment.AttachmentID, opened.Attachment.Revision
		a.transferContextInboxOwner(predecessor, coord)
	}
	return coord, false, errors.New("conversation context successor links contain a cycle")
}

// The predecessor no longer owns pending work after its committed handoff.
// Retire its pump address as we remember the successor, so repeated recovery
// observations don't reopen the same conversation with fresh catalog commands.
func (a *Authority) transferContextInboxOwner(previous, current seam.AttachmentCoordinate) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.inboxOwners == nil {
		a.inboxOwners = map[seam.OpaqueID]seam.AttachmentCoordinate{}
	}
	if a.inboxOwners[previous.ConversationID] == previous {
		delete(a.inboxOwners, previous.ConversationID)
	}
	a.inboxOwners[current.ConversationID] = current
}
