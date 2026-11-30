package diag

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// passShape runs one parent pass that starts n child offers which each fail
// and record their cause, then ends partial with the first failure, named by
// its ref, the way a reconcile pass reports the offers it swallowed.
func passShape(log *slog.Logger, n int) {
	ctx, pass := StartUnit(context.Background(), log, UnitSpec{Kind: "test.reconcile", Module: seam.ModuleDiag})
	var first CauseRef
	for i := range n {
		_, offer := StartUnit(ctx, log, UnitSpec{Kind: "test.worktree.offer", Module: seam.ModuleDiag})
		c := seam.Cause{Code: "ERR-SYNTH-OFFER", Source: "test", Type: "offer_failed", Phase: seam.PhaseCommit,
			Detail: "synthetic offer failure " + string(rune('a'+i))}
		offer.SetOutcome(seam.UnitOutcomeFailed)
		offer.SetEffect(seam.EffectCommitted)
		offer.SetCause(c)
		offer.End(nil)
		if i == 0 {
			first = offer.FailureRef()
		}
	}
	pass.SetOutcome(seam.UnitOutcomePartial)
	pass.SetEffect(seam.EffectCommitted)
	pass.SetCauseFrom(first)
	pass.End(nil)
}

func ringFor(t *testing.T) (*Ring, *slog.Logger, *bytes.Buffer) {
	t.Helper()
	ring := NewRing()
	var out bytes.Buffer
	log := slog.New(New(NewRingHandler(ring), slog.NewJSONHandler(&out, &slog.HandlerOptions{Level: LevelTrace})))
	return ring, log, &out
}

// One failed offer pages once, three page three times: the pass that ends
// partial because of them is folded into the first offer's row. The pass's
// own event still reaches every sink at ERROR, partial, with the cause.
func TestChildCausedFailurePagesOnce(t *testing.T) {
	for _, c := range []struct{ n int }{{1}, {3}} {
		ring, log, out := ringFor(t)
		passShape(log, c.n)
		rows, _, _, badge, _ := ring.Snapshot(0, 50)
		if len(rows) != c.n || badge != c.n {
			t.Fatalf("%d failed offers: %d rows, badge %d: %+v", c.n, len(rows), badge, rows)
		}
		firstOffer := rows[len(rows)-1]
		if firstOffer.Attrs[alsoEndedKey] != "test.reconcile partial" || firstOffer.Message != "test.worktree.offer failed" {
			t.Fatalf("first offer row = %+v", firstOffer)
		}
		var pass string
		for _, line := range strings.Split(out.String(), "\n") {
			if strings.Contains(line, `"unit_kind":"test.reconcile"`) {
				pass = line
			}
		}
		for _, want := range []string{`"level":"ERROR"`, `"outcome":"partial"`, `"detail":"synthetic offer failure a"`,
			`"cause_event_id":"` + firstOffer.Attrs["event_id"] + `"`} {
			if !strings.Contains(pass, want) {
				t.Fatalf("pass event lacks %s: %s", want, pass)
			}
		}
	}
}

// A parent's own failure, with a cause no child recorded, pages on its own.
// So does a parent that ends failed with an error of its own while a child's
// failure sits beside it.
func TestParentsOwnFailureStillPages(t *testing.T) {
	ring, log, _ := ringFor(t)
	ctx, pass := StartUnit(context.Background(), log, UnitSpec{Kind: "test.reconcile", Module: seam.ModuleDiag})
	_, offer := StartUnit(ctx, log, UnitSpec{Kind: "test.worktree.offer", Module: seam.ModuleDiag})
	offer.SetCause(seam.Cause{Code: "ERR-SYNTH-OFFER", Source: "test", Type: "offer_failed", Detail: "synthetic offer failure"})
	offerErr := errors.New("synthetic offer failure")
	offer.End(&offerErr)
	passErr := errors.New("synthetic store write failed")
	pass.End(&passErr)
	rows, _, _, badge, _ := ring.Snapshot(0, 50)
	if len(rows) != 2 || badge != 2 || rows[0].Attrs[KeyCauseEventID] != "" {
		t.Fatalf("rows %d, badge %d: %+v", len(rows), badge, rows)
	}
}

// A grandparent that ends the same way names the child's event, so the chain
// folds into the one row that recorded the cause.
func TestGrandparentFoldsIntoTheChildRow(t *testing.T) {
	ring, log, _ := ringFor(t)
	cause := seam.Cause{Code: "ERR-SYNTH-STEP", Source: "test", Type: "step_failed", Detail: "synthetic step failure"}
	ctx, outer := StartUnit(context.Background(), log, UnitSpec{Kind: "test.outer", Module: seam.ModuleDiag})
	ctx, advance := StartUnit(ctx, log, UnitSpec{Kind: "test.review.advance", Module: seam.ModuleDiag})
	_, step := StartUnit(ctx, log, UnitSpec{Kind: "test.review.step", Module: seam.ModuleDiag})
	step.SetOutcome(seam.UnitOutcomeFailed)
	step.SetCause(cause)
	step.End(nil)
	for _, pair := range [][2]*Unit{{advance, step}, {outer, advance}} {
		pair[0].SetOutcome(seam.UnitOutcomeFailed)
		pair[0].SetCauseFrom(pair[1].FailureRef())
		pair[0].End(nil)
	}
	rows, _, _, badge, _ := ring.Snapshot(0, 50)
	if len(rows) != 1 || badge != 1 || rows[0].Attrs[alsoEndedKey] != "test.review.advance failed; test.outer failed" {
		t.Fatalf("rows %d, badge %d: %+v", len(rows), badge, rows)
	}
}

// A previous session's file folds the same way when both lines are read
// back, in either sink format.
func TestPreviousSessionFoldsAParentIntoItsChildRow(t *testing.T) {
	for _, newSink := range []func(*bytes.Buffer) slog.Handler{
		func(b *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(b, nil) },
		func(b *bytes.Buffer) slog.Handler { return slog.NewTextHandler(b, nil) },
	} {
		var file bytes.Buffer
		passShape(slog.New(New(newSink(&file))), 3)
		ring := NewRing()
		format := "json"
		if !bytes.HasPrefix(file.Bytes(), []byte("{")) {
			format = "text"
		}
		if err := ring.seedPreviousBytes(file.Bytes(), format, time.Time{}); err != nil {
			t.Fatal(err)
		}
		rows, _, _, _, _ := ring.Snapshot(0, 50)
		if len(rows) != 3 || rows[2].Attrs[alsoEndedKey] != "test.reconcile partial" {
			t.Fatalf("%s: %d rows: %+v", format, len(rows), rows)
		}
	}
}

// Nothing folds by value: a separate failure whose cause equals a child's,
// set with SetCause, pages on its own, and a ref names exactly one event, so
// a sibling with the same text keeps its own row. A later SetCause drops the
// ref; a ref from another trace sets the cause and pages on its own.
func TestFoldIsByEventIdentityNotByCauseValue(t *testing.T) {
	same := seam.Cause{Code: "ERR-SYNTH-OFFER", Source: "test", Type: "offer_failed", Detail: "synthetic <redacted> failure"}
	fail := func(ctx context.Context, log *slog.Logger, kind string) *Unit {
		_, u := StartUnit(ctx, log, UnitSpec{Kind: kind, Module: seam.ModuleDiag})
		u.SetOutcome(seam.UnitOutcomeFailed)
		u.SetCause(same)
		u.End(nil)
		return u
	}
	for name, c := range map[string]struct {
		end       func(ctx context.Context, log *slog.Logger, pass *Unit)
		rows      int
		foldsInto string
	}{
		"same value, no ref": {func(ctx context.Context, log *slog.Logger, pass *Unit) {
			fail(ctx, log, "test.offer.a")
			pass.SetCause(same)
		}, 2, ""},
		"ref to one of two siblings with the same text": {func(ctx context.Context, log *slog.Logger, pass *Unit) {
			a := fail(ctx, log, "test.offer.a")
			fail(ctx, log, "test.offer.b")
			pass.SetCauseFrom(a.FailureRef())
		}, 2, "test.offer.a"},
		"ref replaced by a later SetCause": {func(ctx context.Context, log *slog.Logger, pass *Unit) {
			a := fail(ctx, log, "test.offer.a")
			pass.SetCauseFrom(a.FailureRef())
			pass.SetCause(same)
		}, 2, ""},
		"ref from another trace": {func(ctx context.Context, log *slog.Logger, pass *Unit) {
			other := fail(context.Background(), log, "test.offer.a")
			pass.SetCauseFrom(other.FailureRef())
		}, 2, ""},
		"ref before the child ended": {func(ctx context.Context, log *slog.Logger, pass *Unit) {
			_, a := StartUnit(ctx, log, UnitSpec{Kind: "test.offer.a", Module: seam.ModuleDiag})
			pass.SetCauseFrom(a.FailureRef())
			pass.SetCause(same)
			a.SetOutcome(seam.UnitOutcomeFailed)
			a.SetCause(same)
			a.End(nil)
		}, 2, ""},
	} {
		ring, log, out := ringFor(t)
		ctx, pass := StartUnit(context.Background(), log, UnitSpec{Kind: "test.reconcile", Module: seam.ModuleDiag})
		c.end(ctx, log, pass)
		pass.SetOutcome(seam.UnitOutcomePartial)
		pass.SetEffect(seam.EffectCommitted)
		pass.End(nil)
		rows, _, _, badge, _ := ring.Snapshot(0, 50)
		if len(rows) != c.rows || badge != c.rows {
			t.Fatalf("%s: %d rows, badge %d: %+v", name, len(rows), badge, rows)
		}
		folded := ""
		for _, r := range rows {
			if r.Attrs[alsoEndedKey] != "" {
				folded = r.Attrs["unit_kind"]
			}
		}
		if folded != c.foldsInto {
			t.Fatalf("%s: folded into %q, want %q: %+v", name, folded, c.foldsInto, rows)
		}
		if c.foldsInto == "" && strings.Contains(out.String(), KeyCauseEventID) {
			t.Fatalf("%s: an event names a cause event: %s", name, out.String())
		}
	}
}

// A plain record that carries cause_event_id is a row of its own; only a
// unit event folds, and only into a unit event's row of the same trace.
func TestPlainRecordNamingAnEventDoesNotFold(t *testing.T) {
	ring, log, _ := ringFor(t)
	_, u := StartUnit(context.Background(), log, UnitSpec{Kind: "test.offer", Module: seam.ModuleDiag})
	u.SetOutcome(seam.UnitOutcomeFailed)
	u.SetCause(seam.Cause{Code: "ERR-SYNTH", Source: "test", Type: "t", Detail: "synthetic failure"})
	u.End(nil)
	rows, _, _, _, _ := ring.Snapshot(0, 50)
	log.Error("synthetic plain error", "module", string(seam.ModuleDiag), KeyCauseEventID, rows[0].Attrs["event_id"], "trace_id", rows[0].TraceID)
	rows, _, _, badge, _ := ring.Snapshot(0, 50)
	if len(rows) != 2 || badge != 2 {
		t.Fatalf("rows %d, badge %d: %+v", len(rows), badge, rows)
	}
}
