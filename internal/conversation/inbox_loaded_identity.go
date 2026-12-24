package conversation

import (
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Loaded inbox identities are immutable after the parsed state is published.
// They are the ids of items earlier hosts delivered, so an item sent again
// under the same id after a restart is the item, not a second message: a
// host image note's id is derived from its image and cause and the page
// reports the same failure again on every open (QueueImagePresentationNotice).
// Current submissions are in flightMemory.
func indexLoadedInboxIdentities(state *transcriptFileState) {
	for _, line := range state.ordered {
		switch {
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
		case line.Kind == "admission" && len(line.Accepted) > 0:
			var entry struct {
				InboxItems []struct {
					ItemID seam.OpaqueID `json:"item_id"`
				} `json:"inbox_items"`
			}
			if err := json.Unmarshal(line.Accepted, &entry); err != nil {
				// Skipped like an unreadable line; the conversation's sends go on.
				slog.Default().Warn("conversation admission line's inbox items could not be read; they are skipped", "module", string(seam.ModuleConversation),
					"conversation_id", line.ConversationID, "entry_id", line.EntryID, "operation_id", line.OperationID, "cause", err.Error(),
					"effect", "an item of this turn sent again under its id is taken as a new message")
				continue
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
	return files.checkRetainedInboxIdentity(conversation, item)
}

func (files *TranscriptFiles) checkRetainedInboxIdentity(conversation, item seam.OpaqueID) error {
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
