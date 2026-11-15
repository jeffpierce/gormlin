package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// inboxRehomeAttempt retains each exact fact until its outcome is known. It is
// process-local: retained inbox facts are review evidence after a restart.
type inboxRehomeAttempt struct {
	from, to seam.OpaqueID
	item     seam.InboxItem
	phase    string
	cause    error
	snapshot []byte
	queueRaw json.RawMessage
	ioBusy   bool
	ioPanic  bool
}

func inboxRehomePending() error {
	return journalError(seam.CodeConversationBusy, "inbox_rehome_pending", "This message is being moved to the continued conversation. Retry after the move is resolved.")
}

func inboxRehomeOutcomeUnknown() error {
	return journalError(seam.CodeConversationBusy, "inbox_rehome_io_unknown", "The saved message move outcome is unknown. Review the conversation before retrying.")
}

func inboxRehomeStatus(a *inboxRehomeAttempt) error {
	if a != nil && a.ioPanic {
		return inboxRehomeOutcomeUnknown()
	}
	return inboxRehomePending()
}

func (f *flightMemory) checkInboxRehome(conversation seam.OpaqueID) error {
	pending := false
	for _, a := range f.rehomeAttempts {
		if a.from == conversation || a.to == conversation {
			if a.ioPanic {
				return inboxRehomeOutcomeUnknown()
			}
			pending = true
		}
	}
	for _, r := range f.inbox {
		if r.rehome != nil && (r.rehome.from == conversation || r.rehome.to == conversation) {
			if r.rehome.ioPanic {
				return inboxRehomeOutcomeUnknown()
			}
			pending = true
		}
	}
	if pending {
		return inboxRehomePending()
	}
	return nil
}

// Caller holds flight.mu on entry and return. Exact bytes and retained attempt
// identity are frozen before releasing the lock for each disk operation.
func (s *Store) rehomeInboxExact(ctx context.Context, files *TranscriptFiles, f *flightMemory, r *inboxRecord, from, to seam.OpaqueID) error {
	a := r.rehome
	if a == nil || a.from != from || a.to != to {
		return inboxRehomePending()
	}
	for a.phase != "done" {
		if err := validateInboxRehomeLocked(f, r, a); err != nil {
			return err
		}
		conversation := a.to
		value := inboxQueueLine{Op: inboxLineQueue, ItemID: a.item.ItemID, Item: &a.item, Send: a.item.Send}
		if a.phase == "settle" {
			conversation = a.from
			value = inboxQueueLine{Op: inboxLineSettle, ItemID: a.item.ItemID, Cause: "rolled_over"}
		}
		var raw []byte
		var err error
		if a.phase == "queue" && a.queueRaw != nil {
			raw = a.queueRaw
		} else {
			raw, err = json.Marshal(value)
			if err != nil {
				return err
			}
			if a.phase == "queue" {
				a.queueRaw = append(json.RawMessage(nil), raw...)
			}
		}
		cause, phase := a.cause, a.phase
		found := false
		reconcileFailed := false
		err = inboxRehomeIO(f, a, func() error {
			if cause != nil {
				found, err = reconcileTranscriptFact(context.WithoutCancel(ctx), string(conversation), factInboxQueue, json.RawMessage(raw), cause, files)
				if err != nil {
					reconcileFailed = true
					return errors.Join(cause, err)
				}
			}
			if !found {
				return files.AppendFact(ctx, string(conversation), factInboxQueue, json.RawMessage(raw))
			}
			return nil
		})
		if err != nil {
			var attempted *TranscriptAppendError
			if reconcileFailed {
				a.cause = cause
			} else if errors.As(err, &attempted) {
				a.cause = err
			} else {
				a.cause = nil
			}
			return err
		}
		a.cause = nil
		if phase == "queue" {
			a.phase = "settle"
		} else {
			a.phase = "done"
		}
		if found {
			notifyActivityContext(ctx, string(conversation))
		}
		if err := validateInboxRehomeLocked(f, r, a); err != nil {
			return err
		}
	}
	return nil
}

func validateInboxRehomeLocked(f *flightMemory, r *inboxRecord, a *inboxRehomeAttempt) error {
	if a != nil && a.ioPanic {
		return inboxRehomeOutcomeUnknown()
	}
	if a == nil || a.ioBusy || f.inbox[a.item.ItemID] != r || r.rehome != a || f.rehomeAttempts[a.item.ItemID] != a || r.claim != nil ||
		r.item.ConversationID != a.from || r.item.State != "pending" || (a.phase != "queue" && a.phase != "settle" && a.phase != "done") {
		return inboxRehomePending()
	}
	raw, err := snapshotInboxRehome(f, r)
	if err != nil || !bytes.Equal(raw, a.snapshot) {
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
			a.ioPanic = true
			panic(panicValue)
		}
	}()
	return io()
}
