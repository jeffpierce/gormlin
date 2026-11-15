package conversation

import (
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxTabPrefs bounds the saved pin/mute entries of the primary window.
const maxTabPrefs = 1000

type presentationState struct {
	revision      int64
	pinned, muted bool
}

// tabPref is one conversation's saved tab preference (settings.json, inside
// the window entry).
type tabPref struct {
	Revision int64 `json:"revision"`
	Pinned   bool  `json:"pinned,omitempty"`
	Muted    bool  `json:"muted,omitempty"`
}

// presentationOf reads a conversation's saved pin/mute; none saved is the
// zero state (unpinned, unmuted, revision 0).
func (h *contextHub) presentationOf(conversationID seam.OpaqueID) (presentationState, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	entry, _, err := h.windowLocked()
	if err != nil {
		return presentationState{}, err
	}
	p := entry.Prefs[string(conversationID)]
	return presentationState{revision: p.Revision, pinned: p.Pinned, muted: p.Muted}, nil
}

// savePresentation writes one tab's state plus the unpin updates a new pin
// implies, in one durable window write.
func (h *contextHub) savePresentation(conversationID seam.OpaqueID, st presentationState, replaced []seam.ConversationPresentationUpdate) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	entry, found, err := h.windowLocked()
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("conversation: the primary window has no saved state to hold tab preferences: %w", errNotFound)
	}
	if entry.Prefs == nil {
		entry.Prefs = map[string]tabPref{}
	}
	entry.Prefs[string(conversationID)] = tabPref{Revision: st.revision, Pinned: st.pinned, Muted: st.muted}
	for _, u := range replaced {
		entry.Prefs[string(u.ConversationID)] = tabPref{Revision: u.PresentationRevision, Muted: u.Muted}
	}
	// Retain cleared records only for revision ordering; they consume no active
	// preference capacity and cannot make the advertised recovery ineffective.
	active := 0
	for _, pref := range entry.Prefs {
		if pref.Pinned || pref.Muted {
			active++
		}
	}
	if active > maxTabPrefs {
		h.log.Info("conversation: tab preference bound reached", "module", "conversation", "receipt", true, "effect", "the change is refused and the chat says to clear a pin or mute first", "limit", maxTabPrefs, "entries", active)
		return catalogError(seam.CodeProtocolUnqualified, "presentation_updates_capacity", "Too many conversations carry a pin or mute. Clear one before changing another.")
	}
	return h.writeWindowLocked(entry)
}

// otherPins lists the saved pinned tabs other than conversationID, as the
// unpin updates a new pin implies.
func (h *contextHub) otherPins(conversationID seam.OpaqueID) ([]seam.ConversationPresentationUpdate, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	entry, _, err := h.windowLocked()
	if err != nil {
		return nil, err
	}
	var out []seam.ConversationPresentationUpdate
	for id, p := range entry.Prefs {
		if id != string(conversationID) && p.Pinned {
			out = append(out, seam.ConversationPresentationUpdate{ConversationID: seam.OpaqueID(id), Muted: p.Muted, PresentationRevision: p.Revision + 1})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ConversationID < out[j].ConversationID })
	return out, nil
}
