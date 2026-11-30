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
// and record their cause, then ends partial with the first failure's cause,
// the way a reconcile pass reports the offers it swallowed. phase is the
// phase the parent states (a review pass states its own).
func passShape(log *slog.Logger, n int, phase seam.Phase) {
	ctx, pass := StartUnit(context.Background(), log, UnitSpec{Kind: "test.reconcile", Module: seam.ModuleDiag})
	var first seam.Cause
	for i := range n {
		_, offer := StartUnit(ctx, log, UnitSpec{Kind: "test.worktree.offer", Module: seam.ModuleDiag})
		c := seam.Cause{Code: "ERR-SYNTH-OFFER", Source: "test", Type: "offer_failed", Phase: seam.PhaseCommit,
			Detail: "synthetic offer failure " + string(rune('a'+i))}
		offer.SetOutcome(seam.UnitOutcomeFailed)
		offer.SetEffect(seam.EffectCommitted)
		offer.SetCause(c)
		offer.End(nil)
		if i == 0 {
			first = c
		}
	}
	first.Phase = phase
	pass.SetOutcome(seam.UnitOutcomePartial)
	pass.SetEffect(seam.EffectCommitted)
	pass.SetCause(first)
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
	for _, c := range []struct {
		n     int
		phase seam.Phase
	}{{1, seam.PhaseReconciliation}, {3, seam.PhaseReconciliation}, {1, seam.PhaseCommit}, {3, seam.PhaseCommit}} {
		ring, log, out := ringFor(t)
		passShape(log, c.n, c.phase)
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
	for _, u := range []*Unit{step, advance, outer} {
		u.SetOutcome(seam.UnitOutcomeFailed)
		u.SetCause(cause)
		u.End(nil)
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
		passShape(slog.New(New(newSink(&file))), 3, seam.PhaseReconciliation)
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
