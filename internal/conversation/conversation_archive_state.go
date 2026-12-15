package conversation

import (
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// droppedState counts what leaving the catalog removed from this process.
type droppedState struct{ tabs, attachments, frames, memory int }

// agentsRoutedTo lists the standing agents whose current conversation is id.
func (h *contextHub) agentsRoutedTo(id seam.OpaqueID) ([]string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.loadRoutesLocked(); err != nil {
		return nil, err
	}
	var agents []string
	for key, r := range h.routes {
		if r.conversation == id {
			agents = append(agents, key)
		}
	}
	return agents, nil
}

// dropConversationState removes the conversation from the saved window tabs,
// the open attachments, the tab presentation and the frame book. forever also
// removes its saved workspace. The catalog itself is the transcript folder.
// The callers bump the catalog revision (and push it) once this returns.
func dropConversationState(id seam.OpaqueID, forever bool) (droppedState, error) {
	var out droppedState
	live.mu.Lock()
	for _, a := range live.attachments {
		if a.ConversationID == id && !a.Closed {
			a.Closed, a.Revision = true, a.Revision+1
			out.attachments++
		}
	}
	live.mu.Unlock()

	frameStore.mu.Lock()
	out.frames = len(frameStore.byID[string(id)])
	for _, frame := range frameStore.byID[string(id)] {
		delete(frameStore.byKey, workFrameKey{frame.OperationID, frame.EventKey})
	}
	delete(frameStore.byID, string(id))
	frameStore.mu.Unlock()

	flight, dropped, archived := dropFlightMemory(id, forever)
	out.memory = dropDiscordMemory(id) + flight
	// A deleted conversation's queued items leave with it (items the inbox
	// queue log holds that are not in memory yet are settled by the restore,
	// which finds no transcript for them). An archived one's waiting messages
	// stay in the inbox queue log, held for review, and come back with it; a
	// restart meanwhile holds them the same way, since their conversation is
	// archived (inbox_restore_boot.go).
	cause := inboxCauseArchived
	if forever {
		cause = inboxCauseDeleted
	}
	hs, _ := hub.homes()
	settleQueuedInbox(slog.Default(), hs, dropped, cause)
	holdArchivedInbox(hs, archived)

	hub.mu.Lock()
	defer hub.mu.Unlock()
	entry, found, err := hub.windowLocked()
	if err != nil {
		return out, err
	}
	if found {
		tabs := make([]string, 0, len(entry.Tabs))
		for _, tab := range entry.Tabs {
			if tab != string(id) {
				tabs = append(tabs, tab)
			}
		}
		clearActive := entry.Active != nil && *entry.Active == string(id)
		_, hadPrefs := entry.Prefs[string(id)]
		delete(entry.Prefs, string(id))
		if removed := len(entry.Tabs) - len(tabs); removed > 0 || clearActive || hadPrefs {
			out.tabs = removed
			// The revision stays: the window that still shows the tab closes it and
			// saves against the revision it holds.
			entry.Tabs = tabs
			if clearActive {
				entry.Active = nil
			}
			if err = hub.writeWindowLocked(entry); err != nil {
				return out, err
			}
		}
	}
	if forever {
		hs, homeErr := hub.homes()
		if homeErr != nil {
			return out, homeErr
		}
		saved := map[string]workspaceEntry{}
		if _, err = hs.Settings.Read(sectionWorkspaces, &saved); err != nil {
			return out, fmt.Errorf("conversation: read workspaces: %w", err)
		}
		if _, ok := saved[string(id)]; ok {
			delete(saved, string(id))
			if err = hs.Settings.Write(sectionWorkspaces, saved); err != nil {
				return out, fmt.Errorf("conversation: persist workspaces after deleting %s: %w", id, err)
			}
		}
	}
	return out, nil
}
