package goals

import (
	"context"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func cancellationPending(state string) bool {
	return state == "dispatch_pending" || state == "requested"
}

// PendingGoalCancellations lists, from the goal files, every stop cancellation
// still dispatch_pending or requested that was recorded before the cutoff. At
// startup the cutoff is the process start: anything older was left by a
// process that ended before it observed the cancel.
func (s *Store) PendingGoalCancellations(_ context.Context, before time.Time) ([]seam.GoalCancellationObservation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	goals, err := s.all()
	if err != nil {
		return nil, err
	}
	var out []seam.GoalCancellationObservation
	for _, g := range goals {
		for _, c := range g.body.Cancellations {
			if cancellationPending(c.State) && c.ObservedAt.Before(before) {
				out = append(out, c)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ObservedAt.Before(out[j].ObservedAt) })
	return out, nil
}

// settleReceiptCancellations moves a stop receipt's cancellation label from
// pending to observed once every cancellation recorded for its operations has
// a result. It never touches a receipt that still has one pending.
func settleReceiptCancellations(g *goal) {
	for i := range g.body.Receipts {
		r := &g.body.Receipts[i]
		if r.Cancellation != "cancellation_dispatch_pending" {
			continue
		}
		pending := false
		for _, ref := range r.OperationRefs {
			for _, c := range g.body.Cancellations {
				pending = pending || c.OperationID == ref.OperationID && cancellationPending(c.State)
			}
		}
		if !pending {
			r.Cancellation = "cancellation_observed"
		}
	}
}
