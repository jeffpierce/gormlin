package jobs

import "github.com/jeffpierce/gormlin/internal/seam"

// RebuildOutbox re-queues the result of every detached job that ended but was
// never enrolled in its parent's inbox, from the waiter and record kept in the
// job file. It runs once at start, after recovery has settled what it can, and
// returns the number of results queued.
func (s *Store) RebuildOutbox() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.all()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, b := range all {
		w, r := b.Waiter, b.Record
		if r.State != seam.JobTerminal || w == nil || w.State != seam.JobWaiterTerminal ||
			w.TransferCommandID == "" || !b.ResultDeliveredAt.IsZero() {
			continue
		}
		if _, queued := s.outboxByJob[r.JobTarget]; queued {
			continue
		}
		s.insertResult(seam.JobTerminalResult{
			SchemaVersion: seam.JobTerminalResultSchema, Source: r.JobTarget, SourceReceiptID: r.ReceiptID,
			WaiterID: w.WaiterID, Parent: w.Parent, Outcome: r.Outcome, ReasonCode: r.ReasonCode,
			Exit: cloneExit(r.Exit), ObservedAt: r.UpdatedAt,
		}, r.UpdatedAt)
		n++
	}
	s.log.Info("job result outbox rebuilt", "receipt", true, "count", n)
	return n, nil
}
