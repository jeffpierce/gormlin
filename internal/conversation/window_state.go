package conversation

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const primaryWindowSlot = "primary"

// windowEntry is the primary window's saved conversation tabs (settings.json).
type windowEntry struct {
	WindowID    string     `json:"window_id"`
	Revision    int64      `json:"revision"`
	Initialized bool       `json:"initialized"`
	Active      *string    `json:"active_conversation_id,omitempty"`
	Tabs        []string   `json:"tabs"`
	UpdatedAt   *time.Time `json:"updated_at,omitempty"`
}

// windowLocked reads the saved window; found is false before first bind.
func (h *contextHub) windowLocked() (entry windowEntry, found bool, err error) {
	hs, err := h.homes()
	if err != nil {
		return entry, false, err
	}
	if found, err = hs.Settings.Read(sectionWindow, &entry); err != nil {
		return entry, false, fmt.Errorf("conversation: read saved window tabs: %w", err)
	}
	return entry, found, nil
}

func (h *contextHub) writeWindowLocked(entry windowEntry) error {
	hs, err := h.homes()
	if err != nil {
		return err
	}
	if err = hs.Settings.Write(sectionWindow, entry); err != nil {
		return fmt.Errorf("conversation: persist saved window tabs: %w", err)
	}
	h.log.Info("conversation: window tabs saved", "module", "conversation", "window_id", entry.WindowID,
		"revision", entry.Revision, "tabs", len(entry.Tabs))
	return nil
}

func (s *Store) BindPrimaryConversationWindow(ctx context.Context, endpoint seam.SurfaceEndpoint) (seam.WindowConversationState, error) {
	if err := requireEndpointTx(ctx, nil, endpoint); err != nil {
		return seam.WindowConversationState{}, err
	}
	selection, err := readSelectionTx(ctx, nil, endpoint.PrincipalID)
	if err != nil {
		return seam.WindowConversationState{}, err
	}
	hub.mu.Lock()
	entry, found, err := hub.windowLocked()
	if err == nil && !found {
		entry = windowEntry{WindowID: string(seam.NewOpaqueID()), Tabs: []string{}}
		if selection.ConversationID != nil {
			id := string(*selection.ConversationID)
			entry.Initialized, entry.Active, entry.Tabs, entry.UpdatedAt = true, &id, []string{id}, selection.UpdatedAt
		}
		err = hub.writeWindowLocked(entry)
	}
	if err == nil {
		hub.windowEndpoints[endpointKey{endpoint.EndpointID, endpoint.Generation}] = struct{}{}
	}
	hub.mu.Unlock()
	if err != nil {
		return seam.WindowConversationState{}, err
	}
	return s.ReadWindowConversationState(ctx, endpoint)
}

func (s *Store) ReadWindowConversationState(ctx context.Context, endpoint seam.SurfaceEndpoint) (seam.WindowConversationState, error) {
	return readWindowStateTx(ctx, nil, endpoint)
}

type windowStateReader interface {
	catalogReader
	Query(context.Context, string, ...any) (*sql.Rows, error)
}

func readWindowStateTx(ctx context.Context, _ windowStateReader, endpoint seam.SurfaceEndpoint) (seam.WindowConversationState, error) {
	if err := requireEndpointTx(ctx, nil, endpoint); err != nil {
		return seam.WindowConversationState{}, err
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if _, bound := hub.windowEndpoints[endpointKey{endpoint.EndpointID, endpoint.Generation}]; !bound {
		return seam.WindowConversationState{}, fmt.Errorf("conversation: endpoint %s generation %d is not bound to the primary window: %w",
			endpoint.EndpointID, endpoint.Generation, sql.ErrNoRows)
	}
	entry, found, err := hub.windowLocked()
	if err != nil {
		return seam.WindowConversationState{}, err
	}
	if !found {
		return seam.WindowConversationState{}, fmt.Errorf("conversation: the primary window has no saved state: %w", sql.ErrNoRows)
	}
	state := seam.WindowConversationState{WindowID: seam.OpaqueID(entry.WindowID), Revision: entry.Revision,
		Initialized: entry.Initialized, UpdatedAt: entry.UpdatedAt, Tabs: make([]seam.WindowConversationTab, 0, len(entry.Tabs))}
	if entry.Active != nil {
		id := seam.OpaqueID(*entry.Active)
		state.ActiveConversationID = &id
	}
	for _, id := range entry.Tabs {
		state.Tabs = append(state.Tabs, seam.WindowConversationTab{ConversationID: seam.OpaqueID(id)})
	}
	return state, nil
}

var _ seam.ConversationWindowStateStore = (*Store)(nil)
