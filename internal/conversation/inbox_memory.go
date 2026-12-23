package conversation

import (
	"context"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// inboxRecord is one live inbox item. Its queued line in the inbox queue log
// puts it back after a restart until a settle line follows it.
type inboxRecord struct {
	item            seam.InboxItem
	principal       seam.OpaqueID
	mode            string
	requestIdentity []byte
	attempt         seam.OpaqueID
	deliveryClaimID seam.OpaqueID // durably claimed goal/job wake, until its delivery settles
	// durable marks an item with a queued line in the inbox queue log
	// (inbox_queue_log.go).
	durable bool
	// returned marks an item whose turn a steer cut off before its request left:
	// the next turn has it again, in front of what came since.
	returned bool
	// nextTurn marks a steer that is cutting the running turn: the turn it cuts
	// does not take it, the next one does.
	nextTurn        bool
	replay          *inboxReplay
	parkedMergeWake bool
	mergeWakeAbort  *inboxClaimAttempt
	rehome          *inboxRehomeAttempt
	claim           *inboxClaimAttempt
	mutating        bool
}

type inboxSubmissionAttempt struct {
	item            seam.InboxItem
	principal       seam.OpaqueID
	mode            string
	requestIdentity []byte
	control         *inboxControlAttempt
	interrupt       *seam.InboxSubmit
	writing         bool
	// queued: an exact Send now wrote this item's queued line before it
	// cancelled the running turn (signalReservedInterrupt).
	queued bool
}

// flightMemory is the mutex-guarded in-process state of the inbox, live
// controls, wakes and recovery of one Store.
type flightMemory struct {
	mu               sync.Mutex
	inbox            map[seam.OpaqueID]*inboxRecord
	inboxSubmissions map[seam.OpaqueID]*inboxSubmissionAttempt
	// Failed exact interrupts keep their original target and payer on retry.
	interruptRetries map[seam.OpaqueID]*inboxSubmissionAttempt
	rolloverFences   map[seam.OpaqueID]seam.OpaqueID
	rehomeAttempts   map[seam.OpaqueID]*inboxRehomeAttempt
	rehomeBusy       map[seam.OpaqueID]bool
	inboxSeq         int64
	// restored is set once the durable inbox was put back after boot, restoreTried once a
	// restore ran at all (awaitInboxRestore); restoreMu serializes it, reading files without mu.
	restored              bool
	restoreTried          bool
	restoreMu             sync.Mutex
	bootInboxOrder        map[seam.OpaqueID]int // the inbox queue log's items put back at boot, in arrival order
	live                  map[seam.OpaqueID]*liveRecord
	wakes                 map[seam.OpaqueID]*wakeRecord
	wakeSequenceMu        sync.Mutex
	wakeSeq               int64
	wakeVisibilityPending map[seam.OpaqueID]int
	stops                 map[seam.OpaqueID]*seam.RecoveryStopIntent
	previews              map[seam.OpaqueID]seam.RecoveryPreviewSnapshot
	attempts              map[seam.OpaqueID]*seam.SavedProviderAttempt
	events                []*recoveryEvent
	grants                map[seam.OpaqueID]*recoveryGrant
	// appending holds Send-now items queued in memory while their queue line is
	// being written (inbox_interrupt_submit.go). Not claimable.
	appending map[seam.OpaqueID]seam.InboxItem
	// queues are the inbox queue logs this process opened, by path.
	queueMu sync.Mutex
	queues  map[string]*inboxQueueLog
}

// processFlight is the one in-process state. Operation, command and item
// identities are unique, so stores in one process share it; the signatures of
// the free helpers that read it carry no store.
var processFlight = &flightMemory{inbox: map[seam.OpaqueID]*inboxRecord{}, live: map[seam.OpaqueID]*liveRecord{},
	wakes: map[seam.OpaqueID]*wakeRecord{}, stops: map[seam.OpaqueID]*seam.RecoveryStopIntent{},
	previews: map[seam.OpaqueID]seam.RecoveryPreviewSnapshot{}, attempts: map[seam.OpaqueID]*seam.SavedProviderAttempt{},
	grants: map[seam.OpaqueID]*recoveryGrant{}}

func (s *Store) flight() *flightMemory { return processFlight }

// nextInboxSequence is called with f.mu held. Sequences follow the clock, in
// microseconds and always rising within a process, so an item queued now sorts
// after every item an earlier run queued; nothing is delivered before the boot
// restore put those back (awaitInboxRestore). A clock set back across a
// restart can swap two queued messages: accepted, for simplicity.
func (f *flightMemory) nextInboxSequence() int64 {
	f.inboxSeq = max(f.inboxSeq+1, time.Now().UnixMicro())
	return f.inboxSeq
}

// pendingOrdered lists pending items of one conversation: those a cut turn gave
// back, then operator first and in arrival order. boundaryOnly keeps what a
// top-level prime takes at a tool boundary of its running turn: the operator's
// input and unedited child results (gormlin_bugs:114). f.mu must be held.
func (f *flightMemory) pendingOrdered(conversation seam.OpaqueID, boundaryOnly bool) []*inboxRecord {
	var out []*inboxRecord
	for _, r := range f.inbox {
		// An item a delivery has claimed is that delivery's, not waiting input.
		if r.item.ConversationID != conversation || r.item.State != "pending" || r.claim != nil || r.parkedMergeWake {
			continue
		}
		if boundaryOnly && r.item.Origin != "operator" && !boundaryChildResult(r.item) {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].returned != out[j].returned {
			return out[i].returned
		}
		io, jo := out[i].item.Origin == "operator", out[j].item.Origin == "operator"
		if io != jo {
			return io
		}
		left, right := f.bootInboxOrder[out[i].item.ItemID], f.bootInboxOrder[out[j].item.ItemID]
		if left != right {
			return right == 0 || (left != 0 && left < right)
		}
		return out[i].item.ArrivalSequence < out[j].item.ArrivalSequence
	})
	return out
}

// boundaryChildResult is a published child result the operator has not edited.
func boundaryChildResult(item seam.InboxItem) bool {
	return item.ChildResult != nil && item.EditedBy == ""
}

func sortByArrival(rows []*inboxRecord) {
	sort.Slice(rows, func(i, j int) bool { return rows[i].item.ArrivalSequence < rows[j].item.ArrivalSequence })
}

func itemsOf(rows []*inboxRecord) []seam.InboxItem {
	out := make([]seam.InboxItem, 0, len(rows))
	for _, r := range rows {
		out = append(out, visibleInboxItem(r))
	}
	return out
}

func visibleInboxItem(r *inboxRecord) seam.InboxItem {
	item := r.item
	if r.rehome != nil {
		item.Cause = "rollover_settlement_pending"
	}
	return item
}

// MovePendingInbox re-homes still-pending items to a rollover successor. An item
// a delivery has claimed is not pending and stays where it is claimed.
func (s *Store) MovePendingInbox(from, to seam.OpaqueID) (int, error) {
	return s.movePendingInbox(context.Background(), from, to)
}

func (s *Store) movePendingInbox(ctx context.Context, from, to seam.OpaqueID) (int, error) {
	if from == "" || to == "" || from == to {
		return 0, admissionProtocol("inbox_rehome_scope", "A message move requires two different conversations.")
	}
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	var err error
	f := s.flight()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rehomeBusy == nil {
		f.rehomeBusy = make(map[seam.OpaqueID]bool)
	}
	if f.rehomeBusy[from] || f.inboxWritingLocked(from) {
		return 0, inboxRehomePending()
	}
	f.rehomeBusy[from] = true
	defer delete(f.rehomeBusy, from)
	if f.rehomeAttempts == nil {
		f.rehomeAttempts = make(map[seam.OpaqueID]*inboxRehomeAttempt)
	}
	moved := 0
	marked := false
	// A later item can fail after earlier items have moved. Publish those
	// already committed changes even when this call returns an error.
	defer func() {
		if moved > 0 || marked {
			notifyStateContext(ctx, seam.StateTopicConversationInbox, string(from), 0)
			notifyStateContext(ctx, seam.StateTopicConversationInbox, string(to), 0)
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return moved, err
		}
		// An orphaned attempt remains an explicit hold; it is never replaced by
		// a different record with the same item identity.
		for id, a := range f.rehomeAttempts {
			if a.from == from && (a.to != to || f.inbox[id] == nil || f.inbox[id].rehome != a) {
				return moved, inboxRehomePending()
			}
		}
		rows := f.pendingOrdered(from, false)
		if len(rows) == 0 {
			break
		}
		// Freeze the whole observed batch before releasing flight.mu for I/O.
		rows = slices.DeleteFunc(rows, func(r *inboxRecord) bool {
			wake := f.wakes[r.item.ItemID]
			return wake != nil && wake.mergeQualifier != nil && !wake.mergeFollowSuccessors
		})
		if len(rows) == 0 {
			break
		}
		for _, r := range rows {
			if r.rehome == nil {
				item := r.item
				item.ConversationID, item.State = to, "pending"
				r.rehome = &inboxRehomeAttempt{from: from, to: to, item: item, phase: "queue"}
				marked = true
			}
			a := r.rehome
			if a.from != from || a.to != to || a.ioBusy {
				return moved, inboxRehomePending()
			}
			if old := f.rehomeAttempts[r.item.ItemID]; old != nil && old != a {
				return moved, inboxRehomePending()
			}
			f.rehomeAttempts[r.item.ItemID] = a
		}
		for _, r := range rows {
			a := r.rehome
			if err := validateInboxRehomeLocked(f, r, a); err != nil {
				return moved, err
			}
			var sequence int64
			var finishVisibility func()
			if f.wakes[r.item.ItemID] != nil {
				err = inboxRehomeIO(f, a, func() error {
					var reserveErr error
					sequence, finishVisibility, reserveErr = s.reserveWakeVisibility(ctx, to)
					return reserveErr
				})
				if err != nil {
					return moved, err
				}
				if err = validateInboxRehomeLocked(f, r, a); err != nil {
					finishRehomeVisibilityLocked(f, finishVisibility)
					return moved, err
				}
			}
			if r.durable {
				if err = s.rehomeInboxExact(f, r, from, to); err != nil {
					finishRehomeVisibilityLocked(f, finishVisibility)
					s.log.Error("conversation.inbox.rehome_durable_failed", "module", "conversation", "item_id", a.item.ItemID,
						"from_conversation_id", from, "to_conversation_id", to, "phase", a.phase, "cause", err.Error(), "effect", "item remains held; retry rollover settlement")
					return moved, err
				}
			}
			if err = ctx.Err(); err != nil {
				finishRehomeVisibilityLocked(f, finishVisibility)
				return moved, err
			}
			if wake := f.wakes[r.item.ItemID]; wake != nil {
				wake.queueSequence = sequence
			}
			rehomed := r.item
			rehomed.ConversationID = to
			r.item, r.rehome = rehomed, nil
			delete(f.rehomeAttempts, rehomed.ItemID)
			moved++
			finishRehomeVisibilityLocked(f, finishVisibility)
		}
	}
	s.log.Info("conversation.inbox.rehomed", "module", "conversation", "from_conversation_id", from, "to_conversation_id", to, "item_count", moved)
	return moved, nil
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
	return visibleInboxItem(r), true
}
