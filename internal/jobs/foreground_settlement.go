package jobs

import (
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// settleWaiter ends the job's waiter inside b. When the waiter had been
// transferred, the parent must be told, so it returns the terminal result to
// put in the outbox once the job file is written.
func settleWaiter(b *body) *seam.JobTerminalResult {
	w := b.Waiter
	if w == nil || w.State == seam.JobWaiterTerminal {
		return nil
	}
	record := b.Record
	wasTransferred := w.TransferCommandID != ""
	w.State, w.TerminalAt = seam.JobWaiterTerminal, record.UpdatedAt
	w.Revision++
	if !wasTransferred {
		return nil
	}
	result := &seam.JobTerminalResult{
		SchemaVersion: seam.JobTerminalResultSchema, Source: record.JobTarget, SourceReceiptID: record.ReceiptID,
		WaiterID: w.WaiterID, Parent: w.Parent, Outcome: record.Outcome, ReasonCode: record.ReasonCode,
		Exit: cloneExit(record.Exit), ObservedAt: record.UpdatedAt,
	}
	if b.Delivery == nil {
		b.Delivery = &seam.JobResultOutboxRecord{InboxItemID: seam.NewOpaqueID(), ResultID: resultIdentity(*result), Result: *result,
			State: seam.JobResultPending, CreatedAt: record.UpdatedAt, UpdatedAt: record.UpdatedAt}
	}
	return result
}

// resultIdentity is a stable identity for one immutable job, attempt and waiter.
func resultIdentity(result seam.JobTerminalResult) seam.OpaqueID {
	h := sha256.New()
	for _, part := range []seam.OpaqueID{result.Source.JobID, result.Source.JobAttemptID, result.SourceReceiptID, result.WaiterID} {
		_, _ = h.Write([]byte(string(part)))
		_, _ = h.Write([]byte{0})
	}
	return seam.OpaqueID("job-result-" + hex.EncodeToString(h.Sum(nil)))
}

// insertResult puts a pending delivery in the in-process outbox. The caller holds mu.
func (s *Store) insertResult(result seam.JobTerminalResult, at time.Time) {
	id := resultIdentity(result)
	if _, exists := s.outbox[id]; exists {
		return
	}
	active := 0
	for _, row := range s.outbox {
		if row.State == seam.JobResultPending || row.State == seam.JobResultHeld {
			active++
		}
	}
	if active >= maxRebuildQueued {
		s.queued.overflow.Store(true)
		s.afterMutation(func() {
			s.log.Info("job result retained for recovery scan", "job_id", result.Source.JobID,
				"result_id", id, "queue_depth", active, "effect", "queued when a delivery slot becomes available")
		})
		return
	}
	s.outbox[id] = &seam.JobResultOutboxRecord{ResultID: id, Result: result, State: seam.JobResultPending, CreatedAt: at, UpdatedAt: at}
	s.outboxByJob[result.Source] = id
	s.noteOutboxQueuedLocked(id)
	s.afterMutation(func() {
		s.log.Info("job result queued for the parent", "job_id", result.Source.JobID, "job_attempt_id", result.Source.JobAttemptID,
			"result_id", id, "waiter_id", result.WaiterID, "outcome", result.Outcome, "decision", "pending_in_process")
	})
	s.afterMutation(s.resultQueued)
}
