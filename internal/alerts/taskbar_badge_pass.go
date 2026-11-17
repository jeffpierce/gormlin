package alerts

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// badgeRetries bounds the timed retries of one failing read or write; after
// them the next change tries again.
const badgeRetries = 5

// badgeWriter is the loop goroutine's state: what was last written and why
// the last write failed.
type badgeWriter struct {
	d                 *TaskbarBadgeDelivery
	previous, failure string
	retry             statewatch.Backoff
	retries           int
}

// pass reads the badge and writes it when it changed, a reapply was asked
// for, or the last write failed. It returns the next ceiling period boundary,
// or the retry time of a failed read or write when that is sooner.
func (w *badgeWriter) pass(ctx context.Context, now time.Time) time.Time {
	d := w.d
	readCtx, cancelRead := context.WithTimeout(ctx, 5*time.Second)
	badge, boundary, err := w.read(readCtx)
	cancelRead()
	if err != nil {
		badge = seam.AlertBadgeObservation{Observed: false, Reason: "Current alert state is unavailable."}
	}
	if ctx.Err() != nil {
		return time.Time{}
	}
	signature := fmt.Sprintf("%t/%d/%t", badge.Observed, badge.WaitingCount, badge.CeilingStopped)
	force := d.force.Swap(false)
	if err == nil && !force && w.failure == "" && signature == w.previous {
		w.retry.Reset()
		return boundary
	}
	writeCtx, cancelWrite := context.WithTimeout(ctx, 3*time.Second)
	writeErr := d.sender.Set(writeCtx, badge)
	cancelWrite()
	// The failure text is the cause alone; which step failed is its own field.
	failure, stage := "", ""
	switch {
	case err != nil:
		failure, stage = err.Error(), "read"
	case writeErr != nil:
		failure, stage = writeErr.Error(), "write"
	}
	absent := err == nil && errors.Is(writeErr, errBadgeServiceAbsent)
	if absent && failure != w.failure {
		d.log.Info("taskbar badge not shown", "module", "alerts", "receipt", true, "sink", badgeSinkName,
			"decision", "skipped", "cause", failure, "effect", "this desktop shows no badge; the Alerts page says so")
	} else if failure != "" && failure != w.failure {
		d.log.Warn("taskbar badge update failed", "module", "alerts", "sink", badgeSinkName, "stage", stage, "effect", "the taskbar badge is stale until the next successful update", "error", failure)
	} else if failure == "" && (signature != w.previous || w.failure != "") {
		// sink_available=false: written, but the OS settings hide it (the
		// sink's Reason, on the Alerts surface, says which).
		d.log.Info("taskbar badge applied", "module", "alerts", "receipt", true, "sink", badgeSinkName,
			"observed", badge.Observed, "waiting_count", badge.WaitingCount, "ceiling_stopped", badge.CeilingStopped,
			"sink_available", d.sender.Available())
	}
	w.previous, w.failure = signature, failure
	if failure == "" || absent || w.awaitingSink() {
		// An absent badge service is the desktop's normal state: the next
		// change tries again. A sink still starting writes when it is ready.
		w.retry.Reset()
		w.retries = 0
		return boundary
	}
	if w.retries++; w.retries > badgeRetries {
		if w.retries == badgeRetries+1 {
			d.log.Warn("taskbar badge retries stopped", "module", "alerts", "sink", badgeSinkName, "stage", stage, "attempts", badgeRetries,
				"effect", "the badge is written again at the next alert, usage or ceiling change", "error", failure)
		}
		return boundary
	}
	retryAt := now.Add(w.retry.Next())
	if boundary.IsZero() || retryAt.Before(boundary) {
		return retryAt
	}
	return boundary
}

func (w *badgeWriter) read(ctx context.Context) (seam.AlertBadgeObservation, time.Time, error) {
	if reader, ok := w.d.authority.(badgeReader); ok {
		return reader.ReadBadge(ctx)
	}
	view, err := w.d.authority.Read(ctx)
	return view.Badge, time.Time{}, err
}

// awaitingSink reports whether the native sink has not finished starting; its
// readiness reapplies the badge (TaskbarBadgeDelivery.loop).
func (w *badgeWriter) awaitingSink() bool {
	ready, ok := w.d.sender.(badgeSinkReady)
	if !ok {
		return false
	}
	select {
	case <-ready.Ready():
		return false
	default:
		return true
	}
}
