package conversation

import (
	"sort"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// inboxRecord is one live inbox item. The inbox is process state: a pending
// item that was never delivered ends with the process, exactly as a queued
// steer does. Only the delivered result is durable, as a transcript line.
type inboxRecord struct {
	item      seam.InboxItem
	principal seam.OpaqueID
	attempt   seam.OpaqueID
	// durable marks an item whose copy is an inbox_queue line in its
	// conversation's transcript (inbox_durable.go).
	durable bool
}

// flightMemory is the mutex-guarded in-process state of the inbox, live
// controls, wakes and recovery of one Store.
type flightMemory struct {
	mu       sync.Mutex
	inbox    map[seam.OpaqueID]*inboxRecord
	inboxSeq int64
	// restored is set once the durable inbox has been put back after boot.
	restored bool
	live     map[seam.OpaqueID]*liveRecord
	wakes    map[seam.OpaqueID]*wakeRecord
	wakeSeq  int64
	stops    map[seam.OpaqueID]*seam.RecoveryStopIntent
	previews map[seam.OpaqueID]seam.RecoveryPreviewSnapshot
	attempts map[seam.OpaqueID]*seam.SavedProviderAttempt
	events   []*recoveryEvent
	grants   map[seam.OpaqueID]*recoveryGrant
}

// processFlight is the one in-process state. Operation, command and item
// identities are unique, so stores in one process share it; the signatures of
// the free helpers that read it carry no store.
var processFlight = &flightMemory{inbox: map[seam.OpaqueID]*inboxRecord{}, live: map[seam.OpaqueID]*liveRecord{},
	wakes: map[seam.OpaqueID]*wakeRecord{}, stops: map[seam.OpaqueID]*seam.RecoveryStopIntent{},
	previews: map[seam.OpaqueID]seam.RecoveryPreviewSnapshot{}, attempts: map[seam.OpaqueID]*seam.SavedProviderAttempt{},
	grants: map[seam.OpaqueID]*recoveryGrant{}}

func (s *Store) flight() *flightMemory { return processFlight }

// nextInboxSequence is called with f.mu held.
func (f *flightMemory) nextInboxSequence() int64 {
	f.inboxSeq++
	return f.inboxSeq
}

// pendingOrdered lists pending items of one conversation, operator first and
// then in arrival order. f.mu must be held.
func (f *flightMemory) pendingOrdered(conversation seam.OpaqueID, operatorOnly bool) []*inboxRecord {
	var out []*inboxRecord
	for _, r := range f.inbox {
		if r.item.ConversationID != conversation || r.item.State != "pending" {
			continue
		}
		if operatorOnly && r.item.Origin != "operator" {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		io, jo := out[i].item.Origin == "operator", out[j].item.Origin == "operator"
		if io != jo {
			return io
		}
		return out[i].item.ArrivalSequence < out[j].item.ArrivalSequence
	})
	return out
}

func sortByArrival(rows []*inboxRecord) {
	sort.Slice(rows, func(i, j int) bool { return rows[i].item.ArrivalSequence < rows[j].item.ArrivalSequence })
}

func itemsOf(rows []*inboxRecord) []seam.InboxItem {
	out := make([]seam.InboxItem, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.item)
	}
	return out
}

// MovePendingInbox re-homes still-pending items to a rollover successor.
func (s *Store) MovePendingInbox(from, to seam.OpaqueID) int {
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	moved := 0
	for _, r := range f.inbox {
		if r.item.ConversationID == from && r.item.State == "pending" {
			r.item.ConversationID = to
			moved++
			if r.durable {
				if err := rehomeDurableInbox(from, r.item); err != nil {
					s.log.Error("conversation.inbox.rehome_durable_failed", "module", "conversation", "item_id", r.item.ItemID,
						"from_conversation_id", from, "to_conversation_id", to, "cause", err.Error())
				}
			}
		}
	}
	if moved > 0 {
		notifyInbox(from)
		notifyInbox(to)
	}
	s.log.Info("conversation.inbox.rehomed", "module", "conversation", "from_conversation_id", from, "to_conversation_id", to, "item_count", moved)
	return moved
}

// ReadInboxItem returns one item by identity, whoever queued it.
func (s *Store) ReadInboxItem(id seam.OpaqueID) (seam.InboxItem, bool) {
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.inbox[id]
	if !ok {
		return seam.InboxItem{}, false
	}
	return r.item, true
}
