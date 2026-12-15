package diag

import (
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// UnitEventSchemaVersion is the schema_version of the unit event. Bump it when
// a field changes meaning; adding a field does not.
const UnitEventSchemaVersion = 1

// UnitEvent is one finished unit, as built for every transport. The slog
// record and any listener receive the same values. Text fields are already
// bounded and redacted.
type UnitEvent struct {
	EventID        string
	TraceID        string
	UnitID         string
	ParentUnitID   string
	OperationID    seam.OpaqueID
	SessionID      string
	ProcessSeq     uint64
	BuildCommit    string
	ConfigRevision string
	Module         seam.ModuleName
	Kind           string
	StartedAt      time.Time
	EndedAt        time.Time
	Elapsed        time.Duration
	Stages         []UnitStage
	Counts         []UnitCount
	Fields         []slog.Attr
	Outcome        seam.UnitOutcome
	Effect         seam.EffectState
	Cause          seam.Cause
	Panicked       bool
	// OperatorActionable: the producer marked this end as one an operator
	// must act on (MarkOperatorActionable).
	OperatorActionable bool
	// Durable: the producer marked this end for the durable log whatever the
	// floor (MarkDurable).
	Durable bool
	// MustRecord: written whatever the log floor (failure, timeout, partial or
	// unknown outcome, unknown effect, panic, or an operator-actionable or
	// durable end); a failure inside a try its owner makes again is INFO and
	// written whatever the floor (unit_retry.go). Else it follows the floor.
	MustRecord bool
	Level      slog.Level
	Dropped    int
	// Anomalies the producer should know about, empty when none.
	TraceIDConflict string
	OutcomeInvalid  string
	EffectInvalid   string
	// CauseEventID names the event that already recorded Cause, when this
	// unit ended partial or failed with it through SetCauseFrom
	// (unit_recorded.go).
	CauseEventID string
}

// UnitStage is one named stage's accumulated time.
type UnitStage struct {
	Name     string
	Duration time.Duration
}

// UnitCount is one named counter.
type UnitCount struct {
	Name string
	N    int64
}

// End finishes the unit: it writes the one canonical event, then returns.
// Defer it directly (defer unit.End(&err)); only then can it see a panic,
// which it records as failed and re-raises unchanged. errp may be nil.
//
// End never changes *errp and never panics on its own account. A second End
// on the same unit writes nothing and is counted (UnitStats).
func (u *Unit) End(errp *error) {
	p := recover()
	if u != nil {
		var err error
		if errp != nil {
			err = *errp
		}
		u.finish(err, p)
	}
	if p != nil {
		panic(p)
	}
}

func (u *Unit) finish(err error, p any) {
	if !u.ended.CompareAndSwap(false, true) {
		unitDoubleEnds.Add(1)
		return
	}
	ended := time.Now()
	ev, route, ok := u.buildGuarded(err, p, ended)
	if !ok {
		unitEmitFailures.Add(1)
		ev = u.minimalEvent(p, ended)
		route = unitRouteFor(u.log, ev) // must-record: never dropped
	}
	if !emitUnit(u.log, ev, route) {
		unitEmitFailures.Add(1)
		return
	}
	u.noteWritten(ev)
}

// buildGuarded builds the event and reports false if building panicked.
func (u *Unit) buildGuarded(err error, p any, ended time.Time) (ev UnitEvent, route unitRoute, ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	ev, route = u.build(err, p, ended)
	return ev, route, true
}

// build resolves the event. Severity depends only on the outcome, the effect,
// a panic, the operator mark and a try in progress, so it is decided first;
// the cause and the fields, which run producer code (Error, LogValue, String),
// are built only when someone will see them: the record will be written
// (unitRouteFor), a listener is installed, or a try keeps the failure.
func (u *Unit) build(err error, p any, ended time.Time) (UnitEvent, unitRoute) {
	u.mu.Lock()
	setOutcome, setEffect, setCause, causeRef := u.outcome, u.effect, u.cause, u.causeRef
	stages := make([]UnitStage, len(u.stages))
	for i, s := range u.stages {
		stages[i] = UnitStage{Name: s.name, Duration: s.d}
	}
	counts := make([]UnitCount, len(u.counts))
	for i, c := range u.counts {
		counts[i] = UnitCount{Name: c.name, N: c.n}
	}
	raw := append([]slog.Attr(nil), u.fields...)
	dropped, actionable, durable := u.dropped, u.actionable, u.durable
	u.mu.Unlock()

	ev := u.baseEvent(ended)
	ev.Stages, ev.Counts, ev.Dropped = stages, counts, dropped
	ev.Panicked = p != nil
	ev.Outcome = resolveOutcome(setOutcome, err, ev.Panicked)
	if setOutcome != seam.UnitOutcomeUnset && !setOutcome.Valid() {
		ev.OutcomeInvalid = boundText(string(setOutcome), maxKeyBytes)
	}
	ev.Effect = resolveEffect(setEffect, ev.Outcome)
	if setEffect != seam.EffectUnset && !setEffect.Valid() {
		ev.EffectInvalid = boundText(string(setEffect), maxKeyBytes)
	}
	ev.OperatorActionable, ev.Durable = actionable, durable
	shutdownCancellation := hostShutdownCancellation(err) ||
		(setCause.Code == seam.CodeCancelled && setCause.Type == seam.HostShutdownCauseType)
	ev.MustRecord, ev.Level = unitSeverity(ev.Outcome, ev.Effect, ev.Panicked, actionable, shutdownCancellation)
	if u.failureReportedByCaller && ev.Level == slog.LevelError && !ev.Panicked && !actionable &&
		(ev.Effect == seam.EffectNone || ev.Effect == seam.EffectObserved) {
		ev.MustRecord, ev.Level = false, slog.LevelInfo
	}
	req, requested := u.requestedCancel(ev.Outcome, ev.Panicked)
	if requested && !actionable {
		// A requested cancel broke nothing: an INFO receipt whatever the
		// effect, never a must-record failure a parent names (unit_cancel.go).
		ev.MustRecord, ev.Level = false, slog.LevelInfo
	}
	// A failure its owner tries again is no ERROR (unit_retry.go).
	scope := RetryScopeFrom(u.ctx)
	lowered := retryLevel(scope, &ev, actionable)
	if durable && !ev.MustRecord {
		ev.MustRecord = true // at its own level: a durable mark never raises one
	}
	route := unitRouteFor(u.log, ev)
	kept := scope.keeps(ev.Outcome) // the try needs the cause even when the floor drops the record
	if route == routeDrop && unitListener.Load() == nil && !kept {
		return ev, routeDrop
	}

	ev.Fields = make([]slog.Attr, 0, len(raw))
	for _, a := range raw {
		f, good := scalarAttr(a)
		if !good {
			ev.Dropped++
		}
		ev.Fields = append(ev.Fields, f)
	}
	switch {
	case ev.Panicked:
		ev.Cause = causeFromPanic(p)
	case !setCause.IsZero():
		ev.Cause = setCause
	case err != nil && ev.Outcome != seam.UnitOutcomeCompleted && ev.Outcome != seam.UnitOutcomeNoop:
		ev.Cause = causeFromError(err)
	}
	switch {
	case ev.Outcome != seam.UnitOutcomeCancelled || ev.Panicked || shutdownCancellation:
	case requested:
		ev.Fields = append(ev.Fields, u.cancelFields(req, true)...)
		ev.Cause = requestedCancelCause(ev.Cause, req)
	case u.contextEnded():
		ev.Fields = append(ev.Fields, u.cancelFields(req, false)...)
		ev.Cause = u.unrequestedCancelCause(ev.Cause)
	}
	ev.Cause = boundCause(ev.Cause)
	if lowered {
		ev.Fields = append(ev.Fields, slog.Bool(KeyWillRetry, true))
	}
	if kept {
		scope.keep(ev.Kind, ev.Cause, bareEnd(err, setCause)) // after the cause is resolved and bounded
	}
	if !ev.Panicked {
		ev.CauseEventID = causeEventFor(ev.Level, causeRef)
	}
	return ev, route
}

// baseEvent fills every field that cannot fail to build.
func (u *Unit) baseEvent(ended time.Time) UnitEvent {
	session, commit, revision := currentUnitProcess()
	return UnitEvent{
		EventID: mintHexID(16), TraceID: u.traceID, UnitID: u.unitID, ParentUnitID: u.parentID,
		OperationID: seam.OpaqueID(boundText(string(u.opID), maxIDBytes)), SessionID: session,
		ProcessSeq: unitSeq.Add(1), BuildCommit: commit, ConfigRevision: revision,
		Module: u.module, Kind: boundText(u.kind, maxKeyBytes), StartedAt: u.started, EndedAt: ended,
		Elapsed: ended.Sub(u.started), TraceIDConflict: u.conflict,
	}
}

// minimalEvent is written when building the full event failed: the ids, the
// times, and an outcome nobody can vouch for (failed for a panic).
func (u *Unit) minimalEvent(p any, ended time.Time) UnitEvent {
	ev := u.baseEvent(ended)
	ev.Panicked = p != nil
	ev.Outcome = seam.UnitOutcomeUnknown
	if ev.Panicked {
		ev.Outcome = seam.UnitOutcomeFailed
	}
	ev.Effect = seam.EffectUnknown
	ev.Cause = seam.Cause{Source: "diag", Type: "unit_event_build_failed"}
	ev.MustRecord, ev.Level = true, slog.LevelError
	return ev
}

func resolveOutcome(set seam.UnitOutcome, err error, panicked bool) seam.UnitOutcome {
	switch {
	case panicked:
		return seam.UnitOutcomeFailed
	case set.Valid():
		return set
	case set != seam.UnitOutcomeUnset:
		return seam.UnitOutcomeUnknown
	case err == nil:
		return seam.UnitOutcomeCompleted
	}
	return outcomeFromError(err)
}

// resolveEffect: an unrecorded effect is none only where the outcome means no
// effect was attempted; anywhere else it is unknown, because nobody said. A
// recorded effect that is not a named state is unknown whatever the outcome:
// the producer said something, and nobody can read what.
func resolveEffect(set seam.EffectState, outcome seam.UnitOutcome) seam.EffectState {
	switch {
	case set.Valid():
		return set
	case set != seam.EffectUnset:
		return seam.EffectUnknown
	}
	switch outcome {
	case seam.UnitOutcomeNoop, seam.UnitOutcomeRefused, seam.UnitOutcomeHeld:
		return seam.EffectNone
	}
	return seam.EffectUnknown
}

// unitSeverity: humans see the symptom's level; the floor decides only for
// predictable ends. A refusal is predictable (validation saying no is the
// system working) and follows the floor at INFO unless its producer marked
// it operator-actionable; then, like an unknown effect, it is a WARN that
// every floor writes.
func hostShutdownCancellation(err error) bool {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return typed.Code == seam.CodeCancelled && typed.UnderlyingCause.Type == seam.HostShutdownCauseType
	}
	var pointer *seam.TypedError
	return errors.As(err, &pointer) && pointer != nil && pointer.Code == seam.CodeCancelled && pointer.UnderlyingCause.Type == seam.HostShutdownCauseType
}

func unitSeverity(o seam.UnitOutcome, e seam.EffectState, panicked, actionable, shutdownCancellation bool) (must bool, level slog.Level) {
	if shutdownCancellation && o == seam.UnitOutcomeCancelled && !actionable && e.Valid() && e != seam.EffectUnknown {
		return false, slog.LevelDebug
	}
	switch {
	case panicked, o.MustRecord():
		return true, slog.LevelError
	case actionable, e == seam.EffectUnknown:
		return true, slog.LevelWarn
	}
	return false, slog.LevelInfo
}
