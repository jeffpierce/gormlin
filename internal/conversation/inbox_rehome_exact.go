package conversation

import (
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// inboxRehomeAttempt is one item moving to a rollover successor. It is
// process-local.
type inboxRehomeAttempt struct {
	from, to seam.OpaqueID
	item     seam.InboxItem
	phase    string
	snapshot []byte
	ioBusy   bool
	ioPanic  bool
}

func inboxRehomePending() error {
	return journalError(seam.CodeConversationBusy, "inbox_rehome_pending", "This message is being moved to the continued conversation. Retry after the move is resolved.")
}

// inboxRehomeStatus is the one answer a message with a move in flight has: the
// move is not done yet, so retry once it is.
func inboxRehomeStatus(_ *inboxRehomeAttempt) error {
	return inboxRehomePending()
}

func (f *flightMemory) checkInboxRehome(conversation seam.OpaqueID) error {
	pending := false
	for _, a := range f.rehomeAttempts {
		if a.from == conversation || a.to == conversation {
			pending = true
		}
	}
	for _, r := range f.inbox {
		if r.rehome != nil && (r.rehome.from == conversation || r.rehome.to == conversation) {
			pending = true
		}
	}
	if pending {
		return inboxRehomePending()
	}
	return nil
}

// rehomeInboxExact writes the item's queued line again with the successor as
// its conversation; the latest queued line of an item is the one a restart
// puts back. An item that settled meanwhile is not reopened. Caller holds
// flight.mu on entry and return; it is released for the write.
func (s *Store) rehomeInboxExact(f *flightMemory, r *inboxRecord, from, to seam.OpaqueID) error {
	a := r.rehome
	if a == nil || a.from != from || a.to != to {
		return inboxRehomePending()
	}
	if a.phase == "done" {
		return nil
	}
	if err := validateInboxRehomeLocked(f, r, a); err != nil {
		return err
	}
	item, replay := a.item, r.replay
	if err := inboxRehomeIO(f, a, func() error { return s.requeueQueueLog(replayQueueLine(item, replay)) }); err != nil {
		return err
	}
	a.phase = "done"
	return validateInboxRehomeLocked(f, r, a)
}

func validateInboxRehomeLocked(f *flightMemory, r *inboxRecord, a *inboxRehomeAttempt) error {
	if a == nil || a.ioBusy || f.inbox[a.item.ItemID] != r || r.rehome != a || f.rehomeAttempts[a.item.ItemID] != a || r.claim != nil ||
		r.item.ConversationID != a.from || r.item.State != "pending" || (a.phase != "queue" && a.phase != "done") {
		return inboxRehomePending()
	}
	return nil
}

func snapshotInboxRehome(f *flightMemory, r *inboxRecord) ([]byte, error) {
	type wakeSnapshot struct {
		Admission          seam.WakeAdmission
		Command            seam.WakeCreateCommand
		OriginalAttachment *seam.AttachmentCoordinate
		OriginalEndpoint   *seam.SurfaceEndpoint
		QueueSequence      int64
		Stop               *seam.WakeStopReceipt
	}
	var wake *wakeSnapshot
	if w := f.wakes[r.item.ItemID]; w != nil {
		wake = &wakeSnapshot{Admission: w.admission, Command: w.command, OriginalAttachment: w.command.OriginalAttachment, QueueSequence: w.queueSequence, Stop: w.stop}
		if w.command.OriginalAttachment != nil {
			wake.OriginalEndpoint = &w.command.OriginalAttachment.Endpoint
		}
	}
	return json.Marshal(struct {
		Inbox *inboxRecordSnapshot
		Wake  *wakeSnapshot
	}{snapshotInboxRecord(r), wake})
}

// The wake reservation's closure acquires flight.mu itself.
func finishRehomeVisibilityLocked(f *flightMemory, finish func()) {
	if finish == nil {
		return
	}
	f.mu.Unlock()
	defer f.mu.Lock()
	finish()
}

func inboxRehomeIO(f *flightMemory, a *inboxRehomeAttempt, io func() error) (err error) {
	a.ioBusy = true
	f.mu.Unlock()
	defer func() {
		panicValue := recover()
		f.mu.Lock()
		a.ioBusy = false
		if panicValue != nil {
			// A panicked write is a failed write: drop the move so the next
			// attempt marks the item again, and report the failure to the caller.
			if r := f.inbox[a.item.ItemID]; r != nil && r.rehome == a {
				r.rehome = nil
			}
			if f.rehomeAttempts[a.item.ItemID] == a {
				delete(f.rehomeAttempts, a.item.ItemID)
			}
			err = fmt.Errorf("conversation: the move of inbox item %s panicked while writing: %v", a.item.ItemID, panicValue)
		}
	}()
	return io()
}
