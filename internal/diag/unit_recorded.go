package diag

import "github.com/jeffpierce/gormlin/internal/seam"

// A failure pages once. When a child unit's event records a failure (a
// must-record end with a cause), the child tells its parent, by the cause and
// the event that wrote it. When the parent then ends partial or failed with
// the same cause, which is how a pass reports the first failure it swallowed,
// its event keeps that outcome, its level and the cause, and names the
// child's event as cause_event_id. The Recent problems ring folds such an
// event into the child's row (ring_fold.go) instead of adding a second row
// and a second badge count. Every sink still gets the parent's full event.
//
// The same cause means the same code, source, type and detail after the
// bound every event's cause gets; phase, retryability and chain may differ,
// since a parent states the phase it was in. A grandparent that ends the same
// way names the child's event too, never the parent's folded one.

// KeyCauseEventID is the unit event key naming the child event that already
// recorded this event's cause.
const KeyCauseEventID = "cause_event_id"

// maxRecordedCauses bounds what one parent remembers of its children's
// failures; a pass names its first failure, so the first ones are kept.
const maxRecordedCauses = 16

type causeKey struct{ code, source, typ, detail string }

func keyOf(c seam.Cause) causeKey {
	return causeKey{string(c.Code), c.Source, c.Type, c.Detail}
}

type recordedCause struct {
	key     causeKey
	eventID string
}

// recordOnParent tells u's parent that ev, written, recorded a failure.
func (u *Unit) recordOnParent(ev UnitEvent) {
	p := u.parent
	if p == nil || !ev.MustRecord || ev.Cause.IsZero() || ev.EventID == "" {
		return
	}
	id := ev.CauseEventID
	if id == "" {
		id = ev.EventID
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.recorded) < maxRecordedCauses {
		p.recorded = append(p.recorded, recordedCause{key: keyOf(ev.Cause), eventID: id})
	}
}

// recordedEventFor is the event of a child failure with cause c, when u ends
// partial or failed with it.
func (u *Unit) recordedEventFor(outcome seam.UnitOutcome, c seam.Cause) string {
	if (outcome != seam.UnitOutcomePartial && outcome != seam.UnitOutcomeFailed) || c.IsZero() {
		return ""
	}
	k := keyOf(c)
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, r := range u.recorded {
		if r.key == k {
			return r.eventID
		}
	}
	return ""
}
