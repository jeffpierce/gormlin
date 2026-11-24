package conversation

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Loaded inbox identities are immutable after the parsed state is published.
// They reserve retained input from earlier hosts without requiring Send now to
// take the transcript writer's lock. Current submissions are in flightMemory.
func indexLoadedInboxIdentities(state *transcriptFileState) {
	for _, line := range state.ordered {
		switch {
		case line.Kind == factKinds && line.Fact == factInboxQueue:
			var entry struct {
				ItemID seam.OpaqueID `json:"item_id"`
			}
			if err := json.Unmarshal(line.Value, &entry); err != nil {
				state.loadedInboxIdentityError = err
				return
			}
			state.noteLoadedInboxIdentity(entry.ItemID)
		case line.Kind == "message" && line.Message != nil:
			for _, item := range line.Message.InboxItems {
				state.noteLoadedInboxIdentity(item.ItemID)
			}
			if line.Message.WorkingTurns != nil {
				for _, turn := range line.Message.WorkingTurns.Turns {
					for _, link := range turn.ControlLinks {
						state.noteLoadedInboxIdentity(link.InboxItemID)
					}
				}
			}
		case line.Kind == "admission":
			var entry struct {
				InboxItems []struct {
					ItemID seam.OpaqueID `json:"item_id"`
				} `json:"inbox_items"`
			}
			if err := json.Unmarshal(line.Accepted, &entry); err != nil {
				state.loadedInboxIdentityError = err
				return
			}
			for _, item := range entry.InboxItems {
				state.noteLoadedInboxIdentity(item.ItemID)
			}
		}
	}
}

func (state *transcriptFileState) noteLoadedInboxIdentity(id seam.OpaqueID) {
	if id == "" {
		return
	}
	if state.loadedInboxIdentities == nil {
		state.loadedInboxIdentities = make(map[seam.OpaqueID]struct{})
	}
	state.loadedInboxIdentities[id] = struct{}{}
}

func (state *transcriptFileState) checkLoadedInboxIdentity(id seam.OpaqueID) error {
	if state.loadedInboxIdentityError != nil {
		return state.loadedInboxIdentityError
	}
	if _, seen := state.loadedInboxIdentities[id]; seen {
		return inboxIdentityConflict()
	}
	return nil
}

func (s *Store) checkRetainedInboxIdentity(conversation, item seam.OpaqueID) error {
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return err
	}
	if state := files.openState(string(conversation)); state != nil {
		return state.checkLoadedInboxIdentity(item)
	}
	defer files.lockConv(string(conversation), "inbox_retained_identity")()
	state, _, _, err := files.state(string(conversation))
	if err != nil {
		return err
	}
	return state.checkLoadedInboxIdentity(item)
}
