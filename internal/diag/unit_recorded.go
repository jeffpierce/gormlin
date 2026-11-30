package diag

import "github.com/jeffpierce/gormlin/internal/seam"

// A failure pages once, by identity. A unit whose written event records a
// failure (a must-record end with a cause) hands out a CauseRef for that
// event (FailureRef). A parent that ends partial or failed because of that
// failure says so with SetCauseFrom(ref): its event keeps its outcome, its
// level and the child's cause, and names the child's event as
// cause_event_id. The Recent problems ring folds that event into the child's
// row (ring_fold.go) instead of adding a second row and a second badge count.
// Every sink still gets the parent's full event.
//
// Nothing is folded by value: a parent that sets a cause with SetCause, even
// one equal to a child's, names no event and pages on its own, so a separate
// failure that happens to carry the same (redacted) text is never hidden. A
// later SetCause drops the reference, and so does a ref from another trace.
// A grandparent given its child's ref names the event that is still a row,
// never the child's folded one.

// KeyCauseEventID is the unit event key naming the event that already
// recorded this event's cause.
const KeyCauseEventID = "cause_event_id"

// CauseRef names a written unit event that recorded a failure: the event's
// identity and the cause it wrote. Its zero value names nothing.
type CauseRef struct {
	eventID string
	traceID string
	cause   seam.Cause
}

// IsZero reports whether r names no event.
func (r CauseRef) IsZero() bool { return r.eventID == "" }

// Cause is the cause the named event wrote.
func (r CauseRef) Cause() seam.Cause {
	c := r.cause
	c.Chain = append([]string(nil), c.Chain...)
	return c
}

// FailureRef is the reference to u's event, once u has ended and its event
// was written as a failure an operator sees (must-record, with a cause).
// Before that, or for any other end, it is the zero CauseRef.
func (u *Unit) FailureRef() CauseRef {
	if u == nil {
		return CauseRef{}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.written
}

// SetCauseFrom sets u's cause to the failure ref names and records that it
// is that failure. When u ends partial or failed, its event names ref's
// event as cause_event_id. A zero ref changes nothing. A ref from another
// trace sets the cause but names no event, so u pages on its own.
func (u *Unit) SetCauseFrom(ref CauseRef) {
	if u == nil || ref.IsZero() {
		return
	}
	c := ref.Cause()
	u.mu.Lock()
	u.cause, u.causeRef = c, ""
	if ref.traceID == u.traceID {
		u.causeRef = ref.eventID
	}
	u.mu.Unlock()
}

// noteWritten keeps the reference to ev, just written.
func (u *Unit) noteWritten(ev UnitEvent) {
	if !ev.MustRecord || ev.Cause.IsZero() || ev.EventID == "" {
		return
	}
	id := ev.CauseEventID // a folded event points at the row that stays
	if id == "" {
		id = ev.EventID
	}
	ref := CauseRef{eventID: id, traceID: ev.TraceID, cause: ev.Cause}
	ref.cause.Chain = append([]string(nil), ev.Cause.Chain...)
	u.mu.Lock()
	u.written = ref
	u.mu.Unlock()
}

// causeEventFor is the event u's cause came from, when u ends partial or
// failed with the cause SetCauseFrom gave it.
func causeEventFor(outcome seam.UnitOutcome, ref string) string {
	if outcome != seam.UnitOutcomePartial && outcome != seam.UnitOutcomeFailed {
		return ""
	}
	return ref
}
