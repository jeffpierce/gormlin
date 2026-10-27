package jobs

import (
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
	return &seam.JobTerminalResult{
		SchemaVersion: seam.JobTerminalResultSchema, Source: record.JobTarget, SourceReceiptID: record.ReceiptID,
		WaiterID: w.WaiterID, Parent: w.Parent, Outcome: record.Outcome, ReasonCode: record.ReasonCode,
		Exit: cloneExit(record.Exit), ObservedAt: record.UpdatedAt,
	}
}

// insertResult puts a pending delivery in the in-process outbox. The caller holds mu.
func (s *Store) insertResult(result seam.JobTerminalResult, at time.Time) {
	id := seam.NewOpaqueID()
	s.outbox[id] = &seam.JobResultOutboxRecord{ResultID: id, Result: result, State: seam.JobResultPending, CreatedAt: at, UpdatedAt: at}
	s.outboxByJob[result.Source] = id
	s.log.Info("job result queued for the parent", "job_id", result.Source.JobID, "job_attempt_id", result.Source.JobAttemptID,
		"result_id", id, "waiter_id", result.WaiterID, "outcome", result.Outcome, "decision", "pending_in_process")
}
