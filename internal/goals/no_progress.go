package goals

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxNoProgressContinuations bounds automatic continuation: this many
// continuation turns in a row that changed nothing block the goal until the
// operator resumes or stops it.
const maxNoProgressContinuations = 3

// noProgressBlockerKind is the blocker a goal gets when the bound is reached.
const noProgressBlockerKind = "no_progress"

// noProgressRun counts the continuation turns in a row, ending with the one
// whose boundary this is, that made no progress, up to the bound. A
// continuation turn is an operation admitted under an earlier boundary's
// continuation command. It made progress when, between that decision and its
// own boundary, the goal's spec (its steps, their statuses, the plan) changed
// or a child was linked or ended; a progress report that only says something
// is not a change. A turn that is not a continuation (an operator message, the
// turn that created the goal) ends the run, and so does a command boundary
// (an operator resume, a child job's end), which only starts the oldest turn
// counted.
func noProgressRun(g *goal, operation seam.OpaqueID, now time.Time) int {
	run := 0
	endSpec, endAt := g.body.Spec, now
	for operation != "" && run < maxNoProgressContinuations {
		start, ok := continuationStarting(g, operation)
		if !ok {
			break
		}
		from, ok := g.specAt(start.GoalRevision)
		if !ok || !sameSpecContent(from.Spec, endSpec) || childChangedBetween(g, start.RecordedAt, endAt) {
			break
		}
		run++
		operation, endSpec, endAt = start.BoundaryOperationID, from.Spec, start.RecordedAt
	}
	return run
}

// continuationStarting finds the continuation decision whose command admitted
// the operation. An operation admitted by joining existing inbox items took in
// other input and is not a continuation turn.
func continuationStarting(g *goal, operation seam.OpaqueID) (seam.GoalContinuationDecision, bool) {
	for i := len(g.body.Decisions) - 1; i >= 0; i-- {
		d := g.body.Decisions[i]
		if d.Admission != nil && d.Admission.OperationID == operation {
			return d, d.Outcome == seam.GoalBoundaryContinueReady && d.ContinuationCommand != ""
		}
	}
	return seam.GoalContinuationDecision{}, false
}

func sameSpecContent(a, b seam.GoalSpec) bool {
	a.Target, b.Target = seam.GoalTarget{}, seam.GoalTarget{}
	normalizeSpecContent(&a)
	normalizeSpecContent(&b)
	ra, errA := json.Marshal(a)
	rb, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(ra) == string(rb)
}

// childChangedBetween reports whether a child was linked or ended after from
// and no later than to.
func childChangedBetween(g *goal, from, to time.Time) bool {
	within := func(t time.Time) bool { return !t.IsZero() && t.After(from) && !t.After(to) }
	for _, c := range g.body.Children {
		if within(c.LinkedAt) || within(c.ObservedAt) {
			return true
		}
	}
	return false
}

func noProgressBlocker(run int) *seam.GoalBlocker {
	return &seam.GoalBlocker{Kind: noProgressBlockerKind, Cause: fmt.Sprintf(
		"%d continuation turns in a row changed nothing (no step, child or plan change); the goal waits for you to resume or stop it.", run)}
}
