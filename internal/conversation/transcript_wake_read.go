package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TranscriptWake is what a conversation's transcript file says about one
// inbox wake, found by the source reference its inbox item carried. It is read
// from the committed user message (which keeps the inbox items it was sent
// with) and the result line of the same operation, so it is the same after a
// restart as before one. Result is nil when the operation has no result line.
type TranscriptWake struct {
	WorkOriginID seam.OpaqueID
	OperationID  seam.OpaqueID
	Result       *seam.Result
}

// ReadTranscriptWake returns the wake whose inbox item carried sourceRef, or
// nil when the transcript holds no such item.
func (s *Store) ReadTranscriptWake(ctx context.Context, conversationID seam.OpaqueID, sourceRef string) (*TranscriptWake, error) {
	if s == nil || s.transcriptFiles == nil || conversationID == "" || sourceRef == "" {
		return nil, nil
	}
	return s.transcriptFiles.wakeBySourceRef(ctx, string(conversationID), sourceRef)
}

func (f *TranscriptFiles) wakeBySourceRef(ctx context.Context, conversationID, sourceRef string) (*TranscriptWake, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	defer f.lockConv(conversationID, "wake_by_source")()
	if f.openState(conversationID) == nil {
		// A transcript no line of which holds the reference cannot hold a committed
		// message sent with it: say so from the bytes, without parsing the file.
		if absent, err := f.sourceRefAbsent(conversationID, sourceRef); err != nil {
			return nil, err
		} else if absent {
			return nil, nil
		}
	}
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return nil, err
	}
	projection, err := projectCommitted(conversationID, state.ordered)
	if err != nil {
		return nil, err
	}
	var wake *TranscriptWake
	for _, line := range state.ordered {
		if line.Kind != "message" || line.Message == nil || line.Role != "user" || !projection.entries[line.EntryID] {
			continue
		}
		for _, item := range line.Message.InboxItems {
			if item.SourceRef != sourceRef {
				continue
			}
			operation := item.OperationID
			if operation == "" {
				operation = seam.OpaqueID(line.Message.OperationID)
			}
			wake = &TranscriptWake{WorkOriginID: item.ItemID, OperationID: operation}
		}
	}
	if wake == nil || wake.OperationID == "" {
		return wake, nil
	}
	for _, line := range state.ordered {
		if line.Kind != "result" || line.OperationID != string(wake.OperationID) {
			continue
		}
		var result seam.Result
		if json.Unmarshal(line.Result, &result) == nil {
			wake.Result = &result
		}
	}
	return wake, nil
}

// committedInboxItem returns the inbox item a committed user message of the
// conversation was sent with.
func (f *TranscriptFiles) committedInboxItem(ctx context.Context, conversationID string, itemID seam.OpaqueID) (seam.InboxItem, bool, error) {
	if err := ctx.Err(); err != nil {
		return seam.InboxItem{}, false, err
	}
	defer f.lockConv(conversationID, "committed_inbox_item")()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return seam.InboxItem{}, false, err
	}
	projection, err := projectCommitted(conversationID, state.ordered)
	if err != nil {
		return seam.InboxItem{}, false, err
	}
	for _, line := range state.ordered {
		if line.Kind != "message" || line.Message == nil || !projection.entries[line.EntryID] {
			continue
		}
		for _, item := range line.Message.InboxItems {
			if item.ItemID == itemID {
				raw, err := json.Marshal(item)
				if err != nil {
					return seam.InboxItem{}, false, err
				}
				var copy seam.InboxItem
				if err := json.Unmarshal(raw, &copy); err != nil {
					return copy, false, err
				}
				return copy, true, nil
			}
		}
	}
	return seam.InboxItem{}, false, nil
}

// committedInboxMessageID is the id of the committed user message that was
// sent with the inbox item, the durable answer to "which parent message did
// this wake land in" once the in-process inbox record has ended.
func (f *TranscriptFiles) committedInboxMessageID(ctx context.Context, conversationID string, itemID seam.OpaqueID) (seam.OpaqueID, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	defer f.lockConv(conversationID, "committed_inbox_message")()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return "", false, err
	}
	projection, err := projectCommitted(conversationID, state.ordered)
	if err != nil {
		return "", false, err
	}
	for _, line := range state.ordered {
		if line.Kind != "message" || line.Message == nil || line.Role != "user" || !projection.entries[line.EntryID] {
			continue
		}
		for _, item := range line.Message.InboxItems {
			if item.ItemID == itemID {
				return seam.OpaqueID(line.Message.MessageID), true, nil
			}
		}
	}
	return "", false, nil
}

// HoldsInboxSource reports whether an inbox item with sourceRef was committed
// in the parent conversation or in a committed rollover successor of it; an
// item for the parent lands in its newest successor, and one committed before
// the rollover stays in the predecessor.
func (s *Store) HoldsInboxSource(ctx context.Context, parent seam.OpaqueID, sourceRef string) (bool, error) {
	current, err := readCoordinate(ctx, parent)
	if err != nil {
		return false, parentMissingCause(ctx, parent, err) // archived and deleted parents differ (job_result_parent_state.go)
	}
	_, _, successors, err := childResultDestination(ctx, current)
	if err != nil {
		return false, err
	}
	ids := append(make([]seam.OpaqueID, 0, len(successors)+1), parent)
	for id := range successors {
		ids = append(ids, id)
	}
	for _, id := range ids {
		wake, err := s.ReadTranscriptWake(ctx, id, sourceRef)
		if err != nil || wake != nil {
			return wake != nil, err
		}
	}
	return false, nil
}
