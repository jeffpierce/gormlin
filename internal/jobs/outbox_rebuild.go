package jobs

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxRebuildQueued bounds how many results one start re-queues.
const maxRebuildQueued = 500

// ResultCommitted says whether the parent conversation's transcript holds a
// committed inbox item with sourceRef. The transcript is the only record that
// a job result reached its parent.
type ResultCommitted func(ctx context.Context, conversation seam.OpaqueID, sourceRef string) (bool, error)

// JobResultSourceRef is the source reference the inbox item of a job's result
// carries; the conversation publisher writes it and the rebuild looks for it.
func JobResultSourceRef(job seam.OpaqueID) string { return "job " + string(job) }

// RebuildOutbox re-queues the result of every detached job that ended and whose
// parent's transcript holds no committed inbox item for it. It runs once at
// start, after recovery, and returns the number of results queued. A job whose
// transcript could not be read is not queued and is logged as unreadable; the
// next start asks again.
func (s *Store) RebuildOutbox(ctx context.Context, committed ResultCommitted) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.all()
	if err != nil {
		return 0, err
	}
	n, unreadable, capped := 0, 0, 0
	for _, b := range all {
		w, r := b.Waiter, b.Record
		if r.State != seam.JobTerminal || w == nil || w.State != seam.JobWaiterTerminal || w.TransferCommandID == "" {
			continue
		}
		if _, queued := s.outboxByJob[r.JobTarget]; queued {
			continue
		}
		parent := w.Parent.Conversation.ConversationID
		done, err := committed(ctx, parent, JobResultSourceRef(r.JobTarget.JobID))
		var typed seam.TypedError
		if errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing {
			s.log.Info("job result not queued: parent conversation was deleted", "receipt", true,
				"job_id", r.JobTarget.JobID, "conversation_id", parent)
			continue
		}
		if err != nil {
			unreadable++
			s.log.Warn("job result not queued: parent transcript unreadable", "job_id", r.JobTarget.JobID,
				"conversation_id", parent, "cause", err.Error(), "effect", "result not delivered to the parent")
			continue
		}
		if done {
			continue
		}
		if n >= maxRebuildQueued {
			capped++
			continue
		}
		s.insertResult(seam.JobTerminalResult{
			SchemaVersion: seam.JobTerminalResultSchema, Source: r.JobTarget, SourceReceiptID: r.ReceiptID,
			WaiterID: w.WaiterID, Parent: w.Parent, Outcome: r.Outcome, ReasonCode: r.ReasonCode,
			Exit: cloneExit(r.Exit), ObservedAt: r.UpdatedAt,
		}, r.UpdatedAt)
		s.log.Info("job result re-queued: parent transcript has no committed item", "receipt", true,
			"job_id", r.JobTarget.JobID, "conversation_id", parent)
		n++
	}
	if capped > 0 {
		s.log.Warn("job result rebuild bound reached", "bound", maxRebuildQueued, "not_queued", capped, "cause", "rebuild limit", "effect", "remaining results not queued")
	}
	s.log.Info("job result outbox rebuilt", "receipt", true, "count", n, "unreadable", unreadable)
	return n, nil
}
