package message

import (
	"context"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// childNoticeCounts is what a stopped turn's closing line reports about the
// subagents it started. running, finished and unread are subagents the stop
// left running, by their saved state read when the line is written;
// lateStopped and lateUnconfirmed are subagents admitted after the stop.
type childNoticeCounts struct {
	running, finished, unread    int
	lateStopped, lateUnconfirmed int
}

// childStopNotice is the line the person reads after stopping a turn that
// started subagents. A turn's stop ends only that turn, so the line says how
// many of its subagents are still running, and mentions those that had
// already finished, could not be checked, or were admitted after the stop
// only when there are any. A turn ended by application exit gets no line:
// exit is not a stop, and it ends every turn, subagents included.
func (a *Authority) childStopNotice(op *opState) string {
	if a == nil || op == nil {
		return ""
	}
	a.mu.Lock()
	if !op.cancelRequested || op.shutdownCancellation || len(op.ownedChildren) == 0 {
		a.mu.Unlock()
		return ""
	}
	var counts childNoticeCounts
	observers := make(map[seam.OpaqueID]OwnedChildObserver, len(op.ownedChildren))
	for origin, child := range op.ownedChildren {
		switch {
		case child == nil:
		case !child.stopping:
			observers[origin] = child.observer
		case child.completed && child.disposition == ChildStopAlreadyTerminal:
			counts.finished++
		case child.completed && child.disposition == "":
			counts.lateUnconfirmed++
		default:
			counts.lateStopped++
		}
	}
	a.mu.Unlock()
	a.observeLeftChildren(op, observers, &counts)
	return counts.sentence()
}

// observeLeftChildren reads each left-running subagent's saved state in
// parallel, bounded by childStopTimeout; one that cannot be read in time is
// counted as not checked, never as running or finished.
func (a *Authority) observeLeftChildren(op *opState, observers map[seam.OpaqueID]OwnedChildObserver, counts *childNoticeCounts) {
	if len(observers) == 0 {
		return
	}
	started := time.Now()
	ctx, cancel := childStopContext(context.Background())
	defer cancel()
	type observed struct {
		origin   seam.OpaqueID
		finished bool
		err      error
	}
	results := make(chan observed, len(observers))
	for origin, observe := range observers {
		go func(origin seam.OpaqueID, observe OwnedChildObserver) {
			finished, err := observe(ctx)
			results <- observed{origin: origin, finished: finished, err: err}
		}(origin, observe)
	}
	log := a.logWith(op.operationID, op.traceID)
	for remaining := len(observers); remaining > 0; {
		select {
		case result := <-results:
			remaining--
			switch {
			case result.err != nil:
				counts.unread++
				log.Warn("message: child state unreadable after stop", "decision_point", "child_stop_notice",
					"child_work_origin_id", result.origin, "cause_type", typedCauseType(result.err),
					"effect", "the stopped turn's closing line counts it as not checked")
			case result.finished:
				counts.finished++
			default:
				counts.running++
			}
		case <-ctx.Done():
			counts.unread += remaining
			log.Warn("message: child state read timed out after stop", "decision_point", "child_stop_notice",
				"unread", remaining, "timeout_ms", childStopTimeout.Milliseconds(),
				"effect", "the stopped turn's closing line counts them as not checked")
			remaining = 0
		}
	}
	log.Debug("message: stopped turn's children observed", "decision_point", "child_stop_notice",
		"running", counts.running, "finished", counts.finished, "unread", counts.unread,
		"admitted_after_stop_stopped", counts.lateStopped, "admitted_after_stop_unconfirmed", counts.lateUnconfirmed,
		"duration_ms", time.Since(started).Milliseconds())
}

// sentence is one plain sentence in the user-facing vocabulary. User-facing
// vocabulary is "subagent" (project lead, 2026-10-21).
func (n childNoticeCounts) sentence() string {
	var parts []string
	left := n.running + n.finished + n.unread
	switch {
	case n.running > 0:
		parts = append(parts, pluralCount(n.running, "subagent")+" it started "+isAre(n.running)+" still running")
		if n.finished > 0 {
			parts = append(parts, fmtInt(n.finished)+" had already finished")
		}
		if n.unread > 0 {
			parts = append(parts, fmtInt(n.unread)+" could not be checked")
		}
	case n.finished > 0:
		parts = append(parts, pluralCount(n.finished, "subagent")+" it started had already finished")
		if n.unread > 0 {
			parts = append(parts, fmtInt(n.unread)+" could not be checked")
		}
	case n.unread > 0:
		parts = append(parts, pluralCount(n.unread, "subagent")+" it started could not be checked")
	}
	if n.lateStopped > 0 {
		parts = append(parts, lateCount(n.lateStopped, left)+" it was still starting "+wasWere(n.lateStopped)+" stopped too")
	}
	if n.lateUnconfirmed > 0 {
		parts = append(parts, "the stop of "+lateCount(n.lateUnconfirmed, left+n.lateStopped)+" it was still starting could not be confirmed")
	}
	if len(parts) == 0 {
		return ""
	}
	return "Turn stopped; " + joinClauses(parts) + "."
}

// lateCount names the noun only when no earlier clause already did.
func lateCount(count, earlier int) string {
	if earlier > 0 {
		return fmtInt(count)
	}
	return pluralCount(count, "subagent")
}

func joinClauses(parts []string) string {
	if len(parts) == 1 {
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

func isAre(count int) string {
	if count == 1 {
		return "is"
	}
	return "are"
}

func wasWere(count int) string {
	if count == 1 {
		return "was"
	}
	return "were"
}
