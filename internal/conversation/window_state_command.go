package conversation

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SetWindowConversationState replaces the primary window's saved tabs and
// active conversation. Retained tabs keep their place without an attachment;
// a new tab needs its current open attachment.
func (s *Store) SetWindowConversationState(ctx context.Context, endpoint seam.SurfaceEndpoint,
	command seam.WindowConversationStateCommand) (seam.WindowConversationStateReceipt, error) {
	previous, err := readWindowStateTx(ctx, nil, endpoint)
	if err != nil {
		return seam.WindowConversationStateReceipt{}, err
	}
	if err = validateWindowStateCommand(ctx, endpoint, previous, command); err != nil {
		return seam.WindowConversationStateReceipt{}, err
	}
	now := time.Now().UTC()
	hub.mu.Lock()
	entry, found, err := hub.windowLocked()
	if err == nil && !found {
		err = errors.New("conversation: the primary window has no saved state")
	}
	if err == nil {
		entry.Revision++
		entry.Initialized = true
		entry.UpdatedAt = &now
		entry.Tabs = make([]string, 0, len(command.Tabs))
		for _, tab := range command.Tabs {
			entry.Tabs = append(entry.Tabs, string(tab.ConversationID))
		}
		entry.Active = nil
		if command.ActiveConversationID != nil {
			id := string(*command.ActiveConversationID)
			entry.Active = &id
		}
		err = hub.writeWindowLocked(entry)
	}
	hub.mu.Unlock()
	if err != nil {
		return seam.WindowConversationStateReceipt{}, err
	}
	state, err := readWindowStateTx(ctx, nil, endpoint)
	if err != nil {
		return seam.WindowConversationStateReceipt{}, err
	}
	return seam.WindowConversationStateReceipt{State: state, CommandID: command.CommandID, ReceiptID: seam.NewOpaqueID()}, nil
}

func validateWindowStateCommand(ctx context.Context, endpoint seam.SurfaceEndpoint,
	previous seam.WindowConversationState, command seam.WindowConversationStateCommand) error {
	prior := make(map[seam.OpaqueID]struct{}, len(previous.Tabs))
	for _, tab := range previous.Tabs {
		prior[tab.ConversationID] = struct{}{}
	}
	seen := make(map[seam.OpaqueID]struct{}, len(command.Tabs))
	for _, tab := range command.Tabs {
		if tab.ConversationID == "" {
			return errors.New("window conversation tab requires an exact conversation ID")
		}
		if _, duplicate := seen[tab.ConversationID]; duplicate {
			return errors.New("window conversation tab list contains a duplicate ID")
		}
		seen[tab.ConversationID] = struct{}{}
		if tab.AttachmentID == "" {
			if tab.AttachmentRevision != 0 {
				return errors.New("window conversation tab attachment revision has no attachment ID")
			}
			if _, retained := prior[tab.ConversationID]; !retained {
				return catalogError(seam.CodeAttachmentStale, "window_tab_unattached", "A new window tab requires its current open attachment.")
			}
			continue
		}
		if tab.AttachmentRevision <= 0 {
			return errors.New("window conversation tab attachment revision is invalid")
		}
		if _, err := validateAttachmentTx(ctx, nil, seam.AttachmentCoordinate{Endpoint: endpoint,
			AttachmentID: tab.AttachmentID, AttachmentRevision: tab.AttachmentRevision,
			ConversationID: tab.ConversationID}); err != nil {
			return err
		}
	}
	if command.ActiveConversationID != nil {
		if _, ok := seen[*command.ActiveConversationID]; !ok {
			return errors.New("active conversation must be present in the saved tab list")
		}
	}
	return nil
}
