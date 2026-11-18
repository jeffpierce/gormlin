package conversation

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SetWindowConversationState replaces the bound window's tabs and active conversation.
func (s *Store) SetWindowConversationState(ctx context.Context, endpoint seam.SurfaceEndpoint,
	command seam.WindowConversationStateCommand) (seam.WindowConversationStateReceipt, error) {
	if err := validateWindowStateCommand(command); err != nil {
		return seam.WindowConversationStateReceipt{}, err
	}
	now := time.Now().UTC()
	hub.mu.Lock()
	live.mu.Lock()
	entry, err := windowForEndpointLocked(ctx, endpoint)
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
		err = writeEndpointWindowLocked(endpoint, entry)
	}
	state := projectWindowState(entry)
	live.mu.Unlock()
	hub.mu.Unlock()
	if err != nil {
		return seam.WindowConversationStateReceipt{}, err
	}
	return seam.WindowConversationStateReceipt{State: state}, nil
}

func validateWindowStateCommand(command seam.WindowConversationStateCommand) error {
	seen := make(map[seam.OpaqueID]struct{}, len(command.Tabs))
	for _, tab := range command.Tabs {
		if tab.ConversationID == "" {
			return errors.New("window conversation tab requires an exact conversation ID")
		}
		if _, duplicate := seen[tab.ConversationID]; duplicate {
			return errors.New("window conversation tab list contains a duplicate ID")
		}
		seen[tab.ConversationID] = struct{}{}
	}
	if command.ActiveConversationID != nil {
		if _, ok := seen[*command.ActiveConversationID]; !ok {
			return errors.New("active conversation must be present in the saved tab list")
		}
	}
	return nil
}
