package bridge

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SubmitRecovery admits a job that runs at once on its own goroutine, behind no
// key and no other job: a control press, or a longer provider round trip. Valid
// work is never refused for a concurrency ceiling; the lifetime context and
// Close own cancellation and settlement.
func (l *Lanes) SubmitRecovery(which seam.AdmissionLane, corr string, job func(context.Context)) (bool, *seam.Rejection) {
	return l.dispatch(which, "", corr, job, false, nil)
}
