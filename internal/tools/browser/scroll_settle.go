package browser

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
)

// A native wheel is applied by the compositor/renderer after the host call
// returns, so one immediate read usually sees the old offsets. Poll for a few
// frames until the document and target scroller stop moving.
const (
	scrollSettleDeadline = 100 * time.Millisecond // about six 60 Hz frames
	scrollSettleInterval = 16 * time.Millisecond
)

// Settle outcomes, reported as readback_settle.
const (
	settleChanged   = "changed"
	settleMoving    = "moving_at_deadline"
	settleDeadline  = "unchanged_at_deadline"
	settleReadError = "read_failed"
	settleCancelled = "cancelled"
)

type scrollSettle struct {
	After    *dom.ViewportRead
	Err      error
	Attempts int
	Wait     time.Duration
	Outcome  string
}

// settleScrollReadback reads document and target-scroller offsets until two quiet
// intervals follow movement, the deadline passes, a read fails, or ctx ends. A document boundary
// does not skip polling because a nested scroller can still move there.
func settleScrollReadback(ctx context.Context, reader ViewportDOM, before dom.ViewportRead) scrollSettle {
	started := time.Now()
	deadline := started.Add(scrollSettleDeadline)
	var settle scrollSettle
	previous, quiet, moved := before, 0, false
	for {
		settle.Attempts++
		after, err := reader.ReadViewport(ctx, &before.Context)
		if err != nil {
			settle.Err, settle.Outcome = err, settleReadError
			break
		}
		settle.After = &after
		if !sameTargetScroller(before, after) && before.ScrollX == after.ScrollX && before.ScrollY == after.ScrollY {
			settle.Err, settle.Outcome = errors.New("target scroller identity changed or unavailable"), settleReadError
			break
		}
		if scrollReadbackChanged(previous, after) {
			moved, quiet = true, 0
		} else if moved {
			quiet++
			if quiet >= 2 && scrollReadbackChanged(before, after) {
				settle.Outcome = settleChanged
				break
			}
		}
		previous = after
		if !time.Now().Add(scrollSettleInterval).Before(deadline) {
			settle.Outcome = settleDeadline
			if moved && quiet < 2 {
				settle.Outcome = settleMoving
			}
			break
		}
		timer := time.NewTimer(scrollSettleInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			settle.Outcome = settleCancelled
		case <-timer.C:
		}
		if settle.Outcome == settleCancelled {
			break
		}
	}
	settle.Wait = time.Since(started)
	return settle
}

func scrollReadbackChanged(before, after dom.ViewportRead) bool {
	if before.ScrollX != after.ScrollX || before.ScrollY != after.ScrollY {
		return true
	}
	return before.TargetScroller != nil && after.TargetScroller != nil &&
		sameTargetScroller(before, after) && before.TargetScroller.Kind == "nested" &&
		(before.TargetScroller.ScrollX != after.TargetScroller.ScrollX ||
			before.TargetScroller.ScrollY != after.TargetScroller.ScrollY)
}

// Identity is scoped by the qualified native execution context; offsets from
// different elements are never a movement witness.
func sameTargetScroller(before, after dom.ViewportRead) bool {
	a, b := before.TargetScroller, after.TargetScroller
	if a == nil || b == nil || before.Context != after.Context || a.Kind != b.Kind {
		return false
	}
	return a.Kind == "document" || (a.Kind == "nested" && a.Identity != "" && a.Identity == b.Identity)
}
