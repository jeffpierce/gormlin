package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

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
	return s.ReadTranscriptWakeSince(ctx, conversationID, sourceRef, time.Time{})
}

// ReadTranscriptWakeSince limits lookup to transcript writes at or after notBefore.
func (s *Store) ReadTranscriptWakeSince(ctx context.Context, conversationID seam.OpaqueID, sourceRef string, notBefore time.Time) (*TranscriptWake, error) {
	if s == nil || s.transcriptFiles == nil || conversationID == "" || sourceRef == "" {
		return nil, nil
	}
	return s.transcriptFiles.wakeBySourceRef(ctx, string(conversationID), sourceRef, notBefore)
}

func (f *TranscriptFiles) wakeBySourceRef(ctx context.Context, conversationID, sourceRef string, notBefore time.Time) (*TranscriptWake, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	wake, _, indexErr := f.readIndexedHistoricalWake(ctx, conversationID, sourceRef, notBefore)
	if !deliveryIndexUnwired(indexErr) {
		return wake, indexErr
	}
	unlock := f.lockConv(conversationID, "wake_by_source")
	defer unlock()
	if f.openState(conversationID) == nil {
		if !notBefore.IsZero() {
			active, _, pathErr := f.path(conversationID)
			if pathErr != nil {
				return nil, pathErr
			}
			if _, statErr := os.Stat(active); errors.Is(statErr, os.ErrNotExist) {
				archive, archiveErr := f.archivePath(conversationID)
				if archiveErr != nil {
					return nil, archiveErr
				}
				skipped, skipErr := skipGzipArchiveBeforeBound(archive, sourceRef, notBefore)
				if skipErr != nil {
					return nil, skipErr
				}
				if skipped {
					return nil, nil
				}
			} else if statErr != nil {
				return nil, statErr
			}
		}
		absent, err := f.sourceRefAbsent(conversationID, sourceRef)
		if err != nil {
			return nil, err
		}
		if absent {
			return nil, nil
		}
	}
	unlock()
	// A source ref identifies one committed user message. The reverse reader
	// finds its exact result/body pair without materializing unrelated history.
	wake, _, err := f.legacyHistoricalWakeStats(ctx, conversationID, sourceRef, notBefore)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return wake, err
}

// committedInboxItem returns the inbox item a committed user message of the
// conversation was sent with.
func (f *TranscriptFiles) committedInboxItem(ctx context.Context, conversationID string, itemID seam.OpaqueID) (seam.InboxItem, bool, error) {
	if err := ctx.Err(); err != nil {
		return seam.InboxItem{}, false, err
	}
	indexed, _, indexErr := readDeliveryIndex(ctx, f, conversationID, "committed_inbox_item", transcriptIndexStrict, indexedCommittedInboxItem(itemID, false))
	if !deliveryIndexUnwired(indexErr) {
		return indexed.item, indexed.found, indexErr
	}
	defer f.lockConv(conversationID, "committed_inbox_item")()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return seam.InboxItem{}, false, err
	}
	projection, err := keptCommitted(state, conversationID)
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
	indexed, _, indexErr := readDeliveryIndex(ctx, f, conversationID, "committed_inbox_message", transcriptIndexStrict, indexedCommittedInboxItem(itemID, true))
	if !deliveryIndexUnwired(indexErr) {
		return indexed.message, indexed.found, indexErr
	}
	defer f.lockConv(conversationID, "committed_inbox_message")()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return "", false, err
	}
	projection, err := keptCommitted(state, conversationID)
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

type indexedInboxMessage struct {
	item    seam.InboxItem
	message seam.OpaqueID
	found   bool
}

func indexedCommittedInboxItem(itemID seam.OpaqueID, userOnly bool) func(*deliveryIndexRead) (indexedInboxMessage, error) {
	return func(r *deliveryIndexRead) (indexedInboxMessage, error) {
		var out indexedInboxMessage
		root, err := readInboxPage[inboxIndexRoot](r, "")
		if err != nil {
			return out, err
		}
		if err := inboxRefusal(root.Committed); err != nil {
			return out, err
		}
		meta, err := readInboxPage[inboxIndexItem](r, inboxIndexKey("item", itemID))
		if err != nil {
			return out, err
		}
		r.receipt.SelectedEntries = len(meta.Refs)
		for _, ref := range meta.Refs {
			if ref.Kind != "message" {
				continue
			}
			pub, err := readInboxPage[inboxIndexPublication](r, inboxIndexKey("publication", seam.OpaqueID(ref.Entry)))
			if err != nil {
				return out, err
			}
			if pub.Entry == "" {
				continue
			}
			line, err := r.line(ref.Entry, ref.Ordinal)
			if err != nil {
				return out, err
			}
			if line.Kind != "message" || line.Message == nil {
				return out, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
			}
			if userOnly && line.Role != "user" {
				continue
			}
			for _, item := range line.Message.InboxItems {
				if item.ItemID == itemID {
					return indexedInboxMessage{item: item, message: seam.OpaqueID(line.Message.MessageID), found: true}, nil
				}
			}
			return out, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
		}
		return out, nil
	}
}
