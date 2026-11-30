package diag

import (
	"context"
	"log/slog"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// refuseUnit ends one routine refusal (no mark, effect none) with one
// LazyValue field, and reports how many times the value was evaluated.
func refuseUnit(log *slog.Logger, module seam.ModuleName) (evals int) {
	lazy := LazyValue(func() string { evals++; return "synthetic-expensive" })
	func() (err error) {
		_, u := StartUnit(context.Background(), log, UnitSpec{Kind: "test.refuse", Module: module})
		defer u.End(&err)
		u.SetOutcome(seam.UnitOutcomeRefused)
		u.Set("lazy", lazy)
		return nil
	}()
	return evals
}

// A routine event the floor drops builds no fields, so a LazyValue costs
// nothing; written, or seen by a listener, it is evaluated once.
func TestUnitDroppedRoutineEventEvaluatesNoLazyValue(t *testing.T) {
	log, sink := unitLogger(slog.LevelWarn)
	if n := refuseUnit(log, seam.ModuleDiag); n != 0 || len(unitRecords(sink)) != 0 {
		t.Fatalf("dropped event: %d evaluations, %d records; want 0 and 0", n, len(unitRecords(sink)))
	}
	log, sink = unitLogger(slog.LevelInfo)
	if n := refuseUnit(log, seam.ModuleDiag); n != 1 {
		t.Fatalf("written event: %d evaluations, want 1", n)
	}
	wantField(t, onlyUnit(t, sink), "fields.lazy", "synthetic-expensive")

	var seen []UnitEvent
	SetUnitListener(func(ev UnitEvent) { seen = append(seen, ev) })
	defer SetUnitListener(nil)
	log, sink = unitLogger(slog.LevelWarn)
	if n := refuseUnit(log, seam.ModuleDiag); n != 1 {
		t.Fatalf("listener event: %d evaluations, want 1", n)
	}
	if len(unitRecords(sink)) != 0 || len(seen) != 1 || seen[0].Fields[0].Value.String() != "synthetic-expensive" {
		t.Fatalf("listener contract: records=%d seen=%d; want 0 records and one event with resolved fields", len(unitRecords(sink)), len(seen))
	}
}

// A unit with no module follows the floor like any other; the missing module
// is still reported once, and a failure is still written.
func TestUnitWithoutModuleFollowsTheFloor(t *testing.T) {
	missingModuleWarning = sync.Once{}
	log, sink := unitLogger(slog.LevelWarn)
	refuseUnit(log, "")
	if n := len(unitRecords(sink)); n != 0 {
		t.Fatalf("module-less routine refusal written at the WARN floor (%d records)", n)
	}
	warned := false
	for _, r := range sink.snapshot() {
		warned = warned || r.Message == missingModuleMessage
	}
	if !warned {
		t.Fatal("the missing module was not reported")
	}
	func() (err error) {
		_, u := StartUnit(context.Background(), log, UnitSpec{Kind: "test.fail"})
		defer u.End(&err)
		return errWork
	}()
	if recs := unitRecords(sink); len(recs) != 1 || recs[0].Level != slog.LevelError {
		t.Fatalf("module-less failure: %d records, want one ERROR", len(recs))
	}

	log, sink = unitLogger(slog.LevelInfo)
	refuseUnit(log, "")
	wantField(t, onlyUnit(t, sink), "outcome", "refused")

	// A module the logger carries counts as the unit's module.
	log, sink = unitLogger(slog.LevelWarn)
	refuseUnit(log.With(AttrModule, string(seam.ModuleDiag)), "")
	if n := len(unitRecords(sink)); n != 0 {
		t.Fatalf("logger-module routine refusal written at the WARN floor (%d records)", n)
	}
}

// While the boot hold is armed a routine event is kept, as a plain record
// would be, and released when the configured floor admits it.
func TestUnitRoutineEventWaitsForTheBootHold(t *testing.T) {
	sink := new(captureHandler)
	h := New(sink)
	h.HoldBelowFloor(0)
	if n := refuseUnit(slog.New(h), seam.ModuleDiag); n != 1 {
		t.Fatalf("held event: %d evaluations, want 1", n)
	}
	h.SetLevel(slog.LevelInfo)
	if out, ok := h.ReleaseHeld(false); !ok || out.Written != 1 {
		t.Fatalf("release = %+v, %v; want one written", out, ok)
	}
	wantField(t, onlyUnit(t, sink), "fields.lazy", "synthetic-expensive")
}
