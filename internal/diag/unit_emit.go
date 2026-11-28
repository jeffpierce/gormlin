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

// unitWrites decides, before the event's fields are built, whether its record
// is written. A must-record event always is. Any other follows the floor:
// through diag's own Handler that is the same admit rule (floor, or a module
// named by --debug) a plain record gets, and a record the boot hold may still
// release counts as written. A unit with no module, from its spec or from the
// logger, also follows the floor. The Handler forwards a module-less record
// whatever its level (handler.go Handle), which would turn every routine
// event into a write; the missing-module warning still fires once. Any other
// handler decides with its own Enabled.
func unitWrites(log *slog.Logger, ev UnitEvent) bool {
	ctx := context.Background()
	h := log.Handler()
	dh, own := h.(*Handler)
	if !own {
		return ev.MustRecord || h.Enabled(ctx, ev.Level)
	}
	state := filterState{module: dh.module, hasModule: dh.hasModule}
	if ev.Module != "" {
		state = filterState{module: string(ev.Module), hasModule: true}
	}
	if !state.hasModule {
		dh.warnMissingModule(ctx, UnitEventMessage)
		return ev.MustRecord || ev.Level >= slog.Level(dh.level.Load())
	}
	held := dh.hold != nil && dh.hold.armed.Load() && ev.Level >= slog.LevelDebug
	return ev.MustRecord || dh.admit(state, ev.Level) || held
}

// emitUnit hands a copy of ev to the listener, which sees every finished unit
// whatever the floor, and writes the record when write is true. It reports
// false when either failed; it never panics and never returns an error to the
// work, whose result is already decided.
//
// A must-record event skips the floor. When the logger's handler is diag's
// own, that means forwarding straight to its sinks, the same path crash
// evidence takes past the floor and the boot hold (handler.go Handle). Any
// other handler gets the record without its Enabled check.
func emitUnit(log *slog.Logger, ev UnitEvent, write bool) (ok bool) {
	ok = true
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	if fn := unitListener.Load(); fn != nil {
		ok = callListener(*fn, cloneUnitEvent(ev))
	}
	if !write {
		return ok
	}
	ctx := context.Background()
	r := slog.NewRecord(ev.EndedAt, ev.Level, UnitEventMessage, 0)
	r.AddAttrs(unitAttrs(ev)...)
	h := log.Handler()
	var err error
	if dh, own := h.(*Handler); own && ev.MustRecord {
		err = dh.forward(ctx, r)
	} else {
		err = h.Handle(ctx, r)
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
