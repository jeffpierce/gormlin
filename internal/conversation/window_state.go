package conversation

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const primaryWindowSlot = "primary"

// windowEntry holds bound window tabs. Only the primary slot is persisted.
type windowEntry struct {
	WindowID    string     `json:"window_id"`
	Revision    int64      `json:"revision"`
	Initialized bool       `json:"initialized"`
	Active      *string    `json:"active_conversation_id,omitempty"`
	Tabs        []string   `json:"tabs"`
	UpdatedAt   *time.Time `json:"updated_at,omitempty"`
	// Prefs is the one durable copy of each conversation's tab pin and mute,
	// with the presentation revision the frontend orders updates by.
	Prefs map[string]tabPref `json:"tab_prefs,omitempty"`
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
	h.capturePrimaryWindowActiveLocked(entry)
	h.log.Info("conversation: window tabs saved", "module", "conversation", "window_id", entry.WindowID,
		"revision", entry.Revision, "tabs", len(entry.Tabs))
	return nil
}

func (h *contextHub) capturePrimaryWindowActiveLocked(entry windowEntry) {
	h.primaryWindowActive = ""
	if entry.Active != nil {
		h.primaryWindowActive = seam.OpaqueID(*entry.Active)
	}
}

func (s *Store) BindPrimaryConversationWindow(ctx context.Context, endpoint seam.SurfaceEndpoint) (state seam.WindowConversationState, err error) {
	defer func() { s.logWindowResult("primary_bind", endpoint, state, err) }()
	hub.mu.Lock()
	defer hub.mu.Unlock()
	live.mu.Lock()
	defer live.mu.Unlock()
	selection, err := selectionForEndpointLocked(ctx, endpoint)
	if err != nil {
		return seam.WindowConversationState{}, err
	}
	if live.endpoints[endpoint.EndpointID].viewerWindow != nil {
		return state, windowBindingError("A viewer endpoint cannot bind the primary desktop window.")
	}
	if live.primaryWindowEndpoint != "" && live.primaryWindowEndpoint != endpoint.EndpointID {
		return state, windowBindingError("The primary desktop window is already bound to another endpoint.")
	}
	entry, found, err := hub.windowLocked()
	if err == nil && !found {
		entry = windowEntry{WindowID: string(seam.NewOpaqueID()), Tabs: []string{}}
		if selection.ConversationID != nil {
			id := string(*selection.ConversationID)
			entry.Initialized, entry.Active, entry.Tabs, entry.UpdatedAt = true, &id, []string{id}, selection.UpdatedAt
		}
		err = hub.writeWindowLocked(entry)
	}
	if err != nil {
		return seam.WindowConversationState{}, err
	}
	hub.capturePrimaryWindowActiveLocked(entry)
	live.primaryWindowEndpoint = endpoint.EndpointID
	return projectWindowState(entry), nil
}

func (s *Store) ReadWindowConversationState(ctx context.Context, endpoint seam.SurfaceEndpoint) (seam.WindowConversationState, error) {
	state, err := readWindowState(ctx, endpoint)
	s.logWindowResult("read", endpoint, state, err)
	return state, err
}

func readWindowState(ctx context.Context, endpoint seam.SurfaceEndpoint) (seam.WindowConversationState, error) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	live.mu.Lock()
	defer live.mu.Unlock()
	entry, err := windowForEndpointLocked(ctx, endpoint)
	if err != nil {
		return seam.WindowConversationState{}, err
	}
	if live.primaryWindowEndpoint == endpoint.EndpointID {
		hub.capturePrimaryWindowActiveLocked(entry)
	}
	return projectWindowState(entry), nil
}

func projectWindowState(entry windowEntry) seam.WindowConversationState {
	state := seam.WindowConversationState{WindowID: seam.OpaqueID(entry.WindowID), Revision: entry.Revision,
		Initialized: entry.Initialized, Tabs: make([]seam.WindowConversationTab, 0, len(entry.Tabs))}
	if entry.UpdatedAt != nil {
		updated := *entry.UpdatedAt
		state.UpdatedAt = &updated
	}
	if entry.Active != nil {
		id := seam.OpaqueID(*entry.Active)
		state.ActiveConversationID = &id
	}
	for _, id := range entry.Tabs {
		state.Tabs = append(state.Tabs, seam.WindowConversationTab{ConversationID: seam.OpaqueID(id)})
	}
	return state
}

var _ seam.ConversationWindowStateStore = (*Store)(nil)
