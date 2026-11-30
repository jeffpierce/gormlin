package diag

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// unitLogger returns a logger through diag's own Handler at floor, and the
// sink it writes to.
func unitLogger(floor slog.Level) (*slog.Logger, *captureHandler) {
	sink := new(captureHandler)
	h := New(sink)
	h.SetLevel(floor)
	return slog.New(h), sink
}

// unitRecords returns the unit events the sink received.
func unitRecords(sink *captureHandler) []slog.Record {
	var out []slog.Record
	for _, r := range sink.snapshot() {
		if r.Message == UnitEventMessage {
			out = append(out, r)
		}
	}
	return out
}

// flat flattens a record's attributes into dotted keys.
func flat(r slog.Record) map[string]slog.Value {
	out := map[string]slog.Value{}
	var walk func(prefix string, a slog.Attr)
	walk = func(prefix string, a slog.Attr) {
		v := a.Value.Resolve()
		if v.Kind() == slog.KindGroup {
			for _, g := range v.Group() {
				walk(prefix+a.Key+".", g)
			}
			return
		}
		out[prefix+a.Key] = v
	}
	r.Attrs(func(a slog.Attr) bool { walk("", a); return true })
	return out
}

func onlyUnit(t *testing.T, sink *captureHandler) map[string]slog.Value {
	t.Helper()
	recs := unitRecords(sink)
	if len(recs) != 1 {
		t.Fatalf("unit events = %d, want exactly 1", len(recs))
	}
	return flat(recs[0])
}

func wantField(t *testing.T, got map[string]slog.Value, key, want string) {
	t.Helper()
	v, ok := got[key]
	if !ok {
		t.Fatalf("event has no %s; have %v", key, got)
	}
	if v.String() != want {
		t.Fatalf("%s = %q, want %q", key, v.String(), want)
	}
}

func TestUnitPanicIsRecordedOnceAsFailedAndReRaised(t *testing.T) {
	log, sink := unitLogger(slog.LevelWarn)
	work := func() (err error) {
		_, unit := StartUnit(context.Background(), log, UnitSpec{Kind: "test.panic", Module: seam.ModuleDiag})
		defer unit.End(&err)
		unit.SetOutcome(seam.UnitOutcomeCompleted) // a panic overrides a stated outcome
		panic("boom")
	}
	var got any
	func() {
		defer func() { got = recover() }()
		_ = work()
	}()
	if got != "boom" {
		t.Fatalf("re-raised panic = %v, want the original value", got)
	}
	ev := onlyUnit(t, sink)
	wantField(t, ev, "outcome", "failed")
	wantField(t, ev, "effect_state", "unknown")
	wantField(t, ev, "panicked", "true")
	wantField(t, ev, "cause.type", "panic")
	wantField(t, ev, "cause.detail", "boom")
	if recs := unitRecords(sink); recs[0].Level != slog.LevelError {
		t.Fatalf("panic level = %v, want ERROR", recs[0].Level)
	}
}

func TestUnitDoubleEndWritesOnceAndIsCounted(t *testing.T) {
	log, sink := unitLogger(LevelTrace)
	_, before := UnitStats()
	_, unit := StartUnit(context.Background(), log, UnitSpec{Kind: "test.double"})
	unit.End(nil)
	unit.End(nil)
	onlyUnit(t, sink)
	if _, after := UnitStats(); after != before+1 {
		t.Fatalf("double ends counted %d, want %d", after, before+1)
	}
}

func TestUnitNilContextNilLoggerAndNilUnit(t *testing.T) {
	log, sink := unitLogger(LevelTrace)
	ctx, unit := StartUnit(nil, log, UnitSpec{Kind: "test.nilctx"}) // a nil ctx is the case under test
	if ctx == nil || UnitFrom(ctx) != unit {
		t.Fatal("StartUnit(nil ctx) must return a ctx carrying the unit")
	}
	unit.End(nil)
	onlyUnit(t, sink)

	if UnitFrom(nil) != nil {
		t.Fatal("UnitFrom(nil) must be nil")
	}
	var none *Unit
	none.Set("k", 1)
	none.Count("c", 1)
	none.Stage("s")()
	none.SetOutcome(seam.UnitOutcomeFailed)
	none.SetEffect(seam.EffectCommitted)
	none.SetCause(seam.Cause{Type: "x"})
	none.End(nil)
	if none.TraceID() != "" || none.UnitID() != "" {
		t.Fatal("a nil unit has no ids")
	}
	_, def := StartUnit(context.Background(), nil, UnitSpec{Kind: "test.nillog"})
	if def.log == nil {
		t.Fatal("a nil logger must fall back to slog.Default")
	}
}

func TestChildUnitInheritsTraceParentAndOperation(t *testing.T) {
	log, sink := unitLogger(LevelTrace)
	op := seam.NewOpaqueID()
	root := seam.NewOpaqueID()
	ctx, parent := StartUnit(context.Background(), log, UnitSpec{Kind: "test.parent", OperationID: op, TraceID: root})
	if parent.TraceID() != string(root) {
		t.Fatalf("root trace = %q, want the supplied W3C id %q", parent.TraceID(), root)
	}
	other := seam.NewOpaqueID()
	_, child := StartUnit(ctx, log, UnitSpec{Kind: "test.child", TraceID: other})
	child.End(nil)
	parent.End(nil)

	recs := unitRecords(sink)
	if len(recs) != 2 {
		t.Fatalf("unit events = %d, want 2", len(recs))
	}
	c, p := flat(recs[0]), flat(recs[1])
	wantField(t, c, "trace_id", string(root))
	wantField(t, c, "parent_unit_id", parent.UnitID())
	wantField(t, c, "operation_id", string(op))
	wantField(t, c, "trace_id_conflict", string(other))
	wantField(t, p, "parent_unit_id", "")
	if !validHexID(child.UnitID(), 16) || child.UnitID() == parent.UnitID() {
		t.Fatalf("unit ids %q / %q must be distinct W3C span ids", child.UnitID(), parent.UnitID())
	}
	if c["process_seq"].Uint64() >= p["process_seq"].Uint64() {
		t.Fatal("process_seq must rise in finish order")
	}
}

func TestRootMintsAW3CTraceWhenSuppliedIsNotOne(t *testing.T) {
	for _, supplied := range []seam.OpaqueID{"", "not-hex", "00000000000000000000000000000000", "ABCDEF0123456789ABCDEF0123456789"} {
		_, unit := StartUnit(context.Background(), slog.New(new(captureHandler)), UnitSpec{TraceID: supplied})
		if !ValidTraceID(unit.TraceID()) || unit.TraceID() == string(supplied) {
			t.Fatalf("supplied %q: trace %q is not a fresh W3C trace-id", supplied, unit.TraceID())
		}
		if (unit.conflict != "") != (supplied != "") {
			t.Fatalf("supplied %q: conflict = %q", supplied, unit.conflict)
		}
	}
}

// Failures, unknown effects and operator-actionable ends pass every floor,
// the ERROR maximum included; predictable ends, plain refusals among them,
// follow the floor.
func TestUnitFloorRules(t *testing.T) {
	cases := []struct {
		name    string
		floor   slog.Level
		outcome seam.UnitOutcome
		effect  seam.EffectState
		err     error
		act     bool
		written bool
	}{
		{"failure at warn", slog.LevelWarn, "", seam.EffectNone, errors.New("x"), false, true},
		{"failure at error", slog.LevelError, "", seam.EffectNone, errors.New("x"), false, true},
		{"routine refusal at warn", slog.LevelWarn, seam.UnitOutcomeRefused, "", nil, false, false},
		{"routine refusal at info", slog.LevelInfo, seam.UnitOutcomeRefused, "", nil, false, true},
		{"actionable refusal at error", slog.LevelError, seam.UnitOutcomeRefused, "", nil, true, true},
		{"actionable held at warn", slog.LevelWarn, seam.UnitOutcomeHeld, "", nil, true, true},
		{"partial at error", slog.LevelError, seam.UnitOutcomePartial, seam.EffectCommitted, nil, false, true},
		{"undeclared effect at error", slog.LevelError, "", "", nil, false, true},
		{"success at warn", slog.LevelWarn, "", seam.EffectCommitted, nil, false, false},
		{"success at info", slog.LevelInfo, "", seam.EffectCommitted, nil, false, true},
		{"noop at warn", slog.LevelWarn, seam.UnitOutcomeNoop, "", nil, false, false},
	}
	for _, tc := range cases {
		log, sink := unitLogger(tc.floor)
		func() (err error) {
			_, unit := StartUnit(context.Background(), log, UnitSpec{Kind: "test.floor", Module: seam.ModuleDiag})
			defer unit.End(&err)
			unit.SetOutcome(tc.outcome)
			unit.SetEffect(tc.effect)
			if tc.act {
				unit.MarkOperatorActionable()
			}
			return tc.err
		}()
		recs := unitRecords(sink)
		if got := len(recs) == 1; got != tc.written {
			t.Fatalf("%s: written = %v, want %v", tc.name, got, tc.written)
		}
		if !tc.written {
			continue
		}
		_, marked := flat(recs[0])["operator_actionable"]
		if marked != tc.act {
			t.Fatalf("%s: operator_actionable present = %v, want %v", tc.name, marked, tc.act)
		}
		if tc.act && tc.err == nil && recs[0].Level != slog.LevelWarn {
			t.Fatalf("%s: level = %v, want WARN", tc.name, recs[0].Level)
		}
		if tc.outcome == seam.UnitOutcomeRefused && !tc.act && recs[0].Level != slog.LevelInfo {
			t.Fatalf("%s: routine refusal level = %v, want INFO", tc.name, recs[0].Level)
		}
	}
}

// ContextWithUnit hands the unit on without the starting context's
// cancellation: work queued under a cancelled request still has its parent.
func TestContextWithUnitDropsTheStartingContext(t *testing.T) {
	log, sink := unitLogger(LevelTrace)
	start, cancel := context.WithCancel(context.Background())
	started, parent := StartUnit(start, log, UnitSpec{Kind: "test.handoff"})
	cancel()
	if started.Err() == nil {
		t.Fatal("the ctx StartUnit returned should carry the start's cancellation")
	}
	worker := ContextWithUnit(context.Background(), parent)
	if worker.Err() != nil || UnitFrom(worker) != parent {
		t.Fatal("ContextWithUnit must carry the unit and not the start's cancellation")
	}
	if got := ContextWithUnit(worker, nil); got != worker {
		t.Fatal("a nil unit must return ctx unchanged")
	}
	_, child := StartUnit(worker, log, UnitSpec{Kind: "test.worker"})
	child.End(nil)
	parent.End(nil)
	recs := unitRecords(sink)
	if len(recs) != 2 {
		t.Fatalf("unit events = %d, want 2", len(recs))
	}
	wantField(t, flat(recs[0]), "parent_unit_id", parent.UnitID())
}

func TestUnitOutcomeAndCauseFromErrors(t *testing.T) {
	typed := seam.TypedError{Code: seam.CodeRateLimited, Phase: seam.PhaseProvider, Retryability: seam.RetrySafeAfterBackoff,
		UnderlyingCause: seam.UnderlyingCause{Source: "anthropic", Type: "http_429", Message: "slow down", CauseChain: []string{"a"}}}
	cases := []struct {
		err             error
		outcome, effect string
		code, typ       string
	}{
		{context.DeadlineExceeded, "timeout", "unknown", "", "deadline_exceeded"},
		{context.Canceled, "cancelled", "unknown", string(seam.CodeCancelled), "canceled"},
		{typed, "failed", "unknown", string(seam.CodeRateLimited), "http_429"},
	}
	for _, tc := range cases {
		log, sink := unitLogger(LevelTrace)
		_, unit := StartUnit(context.Background(), log, UnitSpec{Kind: "test.err"})
		err := tc.err
		unit.End(&err)
		ev := onlyUnit(t, sink)
		wantField(t, ev, "outcome", tc.outcome)
		wantField(t, ev, "effect_state", tc.effect)
		wantField(t, ev, "cause.type", tc.typ)
		if tc.code != "" {
			wantField(t, ev, "cause.code", tc.code)
		}
		if err == nil || err.Error() != tc.err.Error() { // TypedError is not comparable
			t.Fatalf("End changed the error: %v", err)
		}
	}
}
