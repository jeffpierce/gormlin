package jobs

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PendingHeldJobResultParentChecks counts final holds whose parent has not yet
// been proven ended or gone. Recovery uses it to recheck lifecycle evidence;
// it never puts these rows back in the delivery outbox.
func (s *Store) PendingHeldJobResultParentChecks(ctx context.Context) (int, error) {
	rows, err := s.jobs.ListRetainedStrict(Kind)
	if err != nil {
		return 0, storeErr("list retained command jobs", err)
	}
	pending := 0
	for _, file := range rows {
		if err := ctx.Err(); err != nil {
			return pending, err
		}
		if file.Kind != Kind {
			continue
		}
		row, err := decodeBody(file, seam.JobTarget{})
		if err != nil {
			return pending, err
		}
		if row.Delivery == nil || row.Delivery.State != seam.JobResultHeld ||
			!JobResultHoldIsFinal(row.Delivery.ReasonCode) {
			continue
		}
		status := s.parentStatusFor(ctx, row.Delivery.Result.Parent)
		if status.State == seam.JobResultParentActive || status.State == seam.JobResultParentUnreadable {
			pending++
		}
	}
	return pending, nil
}
