package diag

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// UnitEventMessage is the message of every unit event, so "every canonical
// line" is one filter: msg=unit.end. What the unit was is unit_kind.
const UnitEventMessage = "unit.end"

// unitAttrs renders ev as the record's attributes, in a fixed order. Every
// canonical key is always present so the schema has a fixed width; optional
// anomalies and the cause group appear only when they carry something.
func unitAttrs(ev UnitEvent) []slog.Attr {
	attrs := make([]slog.Attr, 0, 32)
	attrs = append(attrs,
		slog.Int("schema_version", UnitEventSchemaVersion),
		slog.String("event_id", ev.EventID),
		slog.String(seam.KeyTraceID, ev.TraceID),
		slog.String(seam.KeyUnitID, ev.UnitID),
		slog.String(seam.KeyParentUnitID, ev.ParentUnitID),
		slog.String(seam.KeyOperationID, string(ev.OperationID)),
	)
	if ev.SessionID != "" {
		attrs = append(attrs, slog.String("session_id", ev.SessionID))
	}
	attrs = append(attrs,
		slog.Uint64("process_seq", ev.ProcessSeq),
		slog.String("build_commit", ev.BuildCommit),
		slog.String("config_revision", ev.ConfigRevision),
	)
	if ev.Module != "" {
		attrs = append(attrs, slog.String(AttrModule, string(ev.Module)))
	}
	attrs = append(attrs,
		slog.String(seam.KeyUnitKind, ev.Kind),
		slog.Time("started_at", ev.StartedAt),
		slog.Time("ended_at", ev.EndedAt),
		slog.Float64("elapsed_ms", msOf(ev.Elapsed)),
	)
	if len(ev.Stages) > 0 {
		stages := make([]any, 0, len(ev.Stages))
		for _, s := range ev.Stages {
			stages = append(stages, slog.Float64(s.Name, msOf(s.Duration)))
		}
		attrs = append(attrs, slog.Group("stage_ms", stages...))
	}
	attrs = append(attrs,
		slog.String(seam.KeyOutcome, string(ev.Outcome)),
		slog.String(seam.KeyEffectState, string(ev.Effect)),
	)
	if !ev.Cause.IsZero() {
		attrs = append(attrs, causeGroup(ev.Cause))
	}
	if ev.CauseEventID != "" {
		attrs = append(attrs, slog.String(KeyCauseEventID, ev.CauseEventID))
	}
	if ev.Panicked {
		attrs = append(attrs, slog.Bool("panicked", true))
	}
	if ev.OperatorActionable {
		attrs = append(attrs, slog.Bool("operator_actionable", true))
	}
	if ev.Durable {
		attrs = append(attrs, slog.Bool("durable", true))
	}
	if len(ev.Counts) > 0 {
		counts := make([]any, 0, len(ev.Counts))
		for _, c := range ev.Counts {
			counts = append(counts, slog.Int64(c.Name, c.N))
		}
		attrs = append(attrs, slog.Group("counts", counts...))
	}
	if len(ev.Fields) > 0 {
		fields := make([]any, 0, len(ev.Fields))
		for _, f := range ev.Fields {
			fields = append(fields, f)
		}
		attrs = append(attrs, slog.Group("fields", fields...))
	}
	for _, opt := range []slog.Attr{
		{Key: "dropped", Value: slog.IntValue(ev.Dropped)},
		slog.String("trace_id_conflict", ev.TraceIDConflict),
		slog.String("outcome_invalid", ev.OutcomeInvalid),
		slog.String("effect_invalid", ev.EffectInvalid),
	} {
		if !opt.Value.Equal(slog.IntValue(0)) && !opt.Value.Equal(slog.StringValue("")) {
			attrs = append(attrs, opt)
		}
	}
	return attrs
}

func causeGroup(c seam.Cause) slog.Attr {
	parts := make([]any, 0, 7)
	for _, kv := range [][2]string{
		{"code", string(c.Code)}, {"source", c.Source}, {"type", c.Type},
		{"phase", string(c.Phase)}, {"retryability", string(c.Retryability)}, {"detail", c.Detail},
	} {
		if kv[1] != "" {
			parts = append(parts, slog.String(kv[0], kv[1]))
		}
	}
	if len(c.Chain) > 0 {
		parts = append(parts, slog.Any("chain", c.Chain))
	}
	return slog.Group("cause", parts...)
}

// unitRoute is how a finished unit's record is written, decided before its
// fields are built.
type unitRoute int

const (
	routeDrop    unitRoute = iota // not written: below the floor, nothing will release it
	routeHandle                   // the handler's own Handle: floor, debug selection and boot hold
	routeForward                  // diag's own sinks directly: a must-record event skips the floor
	routeHold                     // the boot hold: the floor refuses the event for now, the release may not
)

// unitRouteFor decides, before the event's fields are built, whether and how
// its record is written. A must-record event always is. Any other follows the
// floor: through diag's own Handler that is the same admit rule (floor, or a
// module named by --debug) a plain record gets, and a record the boot hold
// may still release counts as written. A unit with no module, from its spec
// or from the logger, also follows the floor, and while the boot hold is
// armed it is held like any other record, to be judged again once the
// configured level is known. The Handler forwards a module-less record
// whatever its level (handler.go Handle), which would turn every routine
// event into a write, so a held event goes to the hold directly (holdUnit),
// which judges it again if the hold released while it was being built; the
// missing-module warning still fires once. Any other handler decides with
// its own Enabled.
func unitRouteFor(log *slog.Logger, ev UnitEvent) unitRoute {
	ctx := context.Background()
	h := log.Handler()
	dh, own := h.(*Handler)
	switch {
	case !own && (ev.MustRecord || h.Enabled(ctx, ev.Level)):
		return routeHandle
	case !own:
		return routeDrop
	case ev.MustRecord:
		return routeForward
	}
	state := unitFilterState(dh, ev)
	held := dh.hold != nil && dh.hold.armed.Load() && ev.Level >= slog.LevelDebug
	if !state.hasModule {
		dh.warnMissingModule(ctx, UnitEventMessage)
		switch {
		case ev.Level >= slog.Level(dh.level.Load()):
			return routeHandle
		case held:
			return routeHold
		}
		return routeDrop
	}
	switch {
	case dh.admit(state, ev.Level):
		return routeHandle
	case held:
		return routeHold
	}
	return routeDrop
}

// emitUnit hands a copy of ev to the listener, which sees every finished unit
// whatever the floor, and writes the record by route. It reports false when
// either failed; it never panics and never returns an error to the work,
// whose result is already decided.
//
// Through diag's own Handler the record is written by a view of it (unitView)
// in which a derived logger's copy of a canonical key is left out, so each
// key appears once with the event's value. A must-record event is forwarded
// straight to the sinks, the same path crash evidence takes past the floor
// and the boot hold (handler.go Handle). Any other handler gets the record
// without its Enabled check, with whatever its own WithAttrs carries.
func emitUnit(log *slog.Logger, ev UnitEvent, route unitRoute) (ok bool) {
	ok = true
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	if fn := unitListener.Load(); fn != nil {
		ok = callListener(*fn, cloneUnitEvent(ev))
	}
	if route == routeDrop {
		return ok
	}
	ctx := context.Background()
	attrs := unitAttrs(ev)
	r := slog.NewRecord(ev.EndedAt, ev.Level, UnitEventMessage, 0)
	r.AddAttrs(attrs...)
	h := log.Handler()
	dh, own := h.(*Handler)
	if !own {
		return ok && h.Handle(ctx, r) == nil
	}
	view, extra := dh.unitView(attrKeys(attrs))
	r.AddAttrs(extra...)
	var err error
	switch route {
	case routeForward:
		err = view.forward(ctx, r)
	case routeHold:
		err = holdUnit(ctx, view, r, unitFilterState(view, ev))
	default:
		err = view.Handle(ctx, r)
	}
	return ok && err == nil
}

// cloneUnitEvent copies every slice ev shares, so a listener that edits or
// keeps its event can never reach the record the sinks write.
func cloneUnitEvent(ev UnitEvent) UnitEvent {
	ev.Stages = append([]UnitStage(nil), ev.Stages...)
	ev.Counts = append([]UnitCount(nil), ev.Counts...)
	ev.Fields = append([]slog.Attr(nil), ev.Fields...)
	ev.Cause.Chain = append([]string(nil), ev.Cause.Chain...)
	return ev
}

func callListener(fn func(UnitEvent), ev UnitEvent) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	fn(ev)
	return true
}
