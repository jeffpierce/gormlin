package diag

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// retryShape ends one child attempt superseded with its send unknown (a WARN
// row with the timeout cause), then its owner superseded with its send
// unknown and its own cause, linked to the child when link is set.
func retryShape(t *testing.T, link func(owner, child *Unit)) (rows []Entry, out string) {
	t.Helper()
	ring, log, buf := ringFor(t)
	ctx, owner := StartUnit(context.Background(), log, UnitSpec{Kind: "test.retry.owner", Module: seam.ModuleDiag})
	_, child := StartUnit(ctx, log, UnitSpec{Kind: "test.adapter.attempt", Module: seam.ModuleDiag})
	child.SetOutcome(seam.UnitOutcomeSuperseded)
	child.SetEffect(seam.EffectUnknown)
	child.SetCause(seam.Cause{Source: "test", Type: "connection_timeout", Detail: "synthetic read timeout"})
	child.End(nil)
	owner.SetOutcome(seam.UnitOutcomeSuperseded)
	owner.SetEffect(seam.EffectUnknown)
	owner.SetCause(seam.Cause{Source: "test.retry", Type: "retried", Detail: "synthetic attempt retried"})
	link(owner, child)
	owner.End(nil)
	rows, _, _, _, _ = ring.Snapshot(0, 50)
	return rows, buf.String()
}

// Dot pass 3 finding 1: an owner superseded with its send unknown is a WARN
// row like its adapter attempt's, for the same cause. LinkCause folds it into
// the attempt's row by identity; both events still reach every sink at WARN,
// superseded and unknown, and the owner keeps its own cause.
func TestLinkedSupersededParentFoldsIntoTheChildRow(t *testing.T) {
	rows, out := retryShape(t, func(owner, child *Unit) { owner.LinkCause(child.FailureRef()) })
	if len(rows) != 1 || rows[0].Attrs[alsoEndedKey] != "test.retry.owner superseded" {
		t.Fatalf("rows %d: %+v", len(rows), rows)
	}
	var ownerLine string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, `"unit_kind":"test.retry.owner"`) {
			ownerLine = line
		}
	}
	for _, want := range []string{`"level":"WARN"`, `"outcome":"superseded"`, `"effect_state":"unknown"`,
		`"type":"retried"`, `"cause_event_id":"` + rows[0].Attrs["event_id"] + `"`} {
		if !strings.Contains(ownerLine, want) {
			t.Fatalf("owner event lacks %s: %s", want, ownerLine)
		}
	}
}

// Without the link, or with a link a later SetCause dropped, or a ref from
// another trace, the owner is a row of its own.
func TestUnlinkedSupersededParentKeepsItsRow(t *testing.T) {
	for name, link := range map[string]func(owner, child *Unit){
		"no link": func(*Unit, *Unit) {},
		"link dropped by SetCause": func(owner, child *Unit) {
			owner.LinkCause(child.FailureRef())
			owner.SetCause(seam.Cause{Source: "test.retry", Type: "retried", Detail: "synthetic"})
		},
		"ref from another trace": func(owner, _ *Unit) {
			_, otherLog, _ := ringFor(t)
			_, other := StartUnit(context.Background(), otherLog, UnitSpec{Kind: "test.other", Module: seam.ModuleDiag})
			other.SetOutcome(seam.UnitOutcomeFailed)
			other.SetCause(seam.Cause{Source: "test", Type: "other"})
			other.End(nil)
			owner.LinkCause(other.FailureRef())
		},
	} {
		rows, out := retryShape(t, link)
		if len(rows) != 2 || strings.Contains(out, KeyCauseEventID) {
			t.Fatalf("%s: %d rows, want 2 and no cause_event_id: %+v", name, len(rows), rows)
		}
	}
}

// An ERROR tied to a WARN already seen by an operator advances the badge
// cursor once, keeps the cause's identity, and folds subsequent errors
// into the same row without incrementing it again.
func TestFoldPromotesWarnAndCountsErrorOnce(t *testing.T) {
	ring, log, buf := ringFor(t)
	ctx, parent := StartUnit(context.Background(), log, UnitSpec{Kind: "test.parent", Module: seam.ModuleDiag})
	_, child := StartUnit(ctx, log, UnitSpec{Kind: "test.child", Module: seam.ModuleDiag})
	child.SetOutcome(seam.UnitOutcomeSuperseded)
	child.SetEffect(seam.EffectUnknown)
	child.SetCause(seam.Cause{Source: "test", Type: "connection_timeout"})
	child.End(nil)
	ref := child.FailureRef()
	seen, _, _, _, _ := ring.Snapshot(0, 10)
	if len(seen) != 1 || seen[0].Level != "WARN" {
		t.Fatalf("original warning = %+v", seen)
	}
	log.Warn("intervening warning", "module", string(seam.ModuleDiag))
	_, cursor, _, _, _ := ring.Snapshot(0, 10)

	parent.SetOutcome(seam.UnitOutcomeTimeout)
	parent.SetEffect(seam.EffectUnknown)
	parent.SetCauseFrom(ref)
	parent.End(nil)
	rows, latest, latestError, badge, rolled := ring.Snapshot(cursor, 10)
	if len(rows) != 1 || rows[0].Level != "ERROR" || rows[0].Seq != cursor+1 ||
		latest != cursor+1 || latestError != latest || badge != 1 || rolled != 0 ||
		rows[0].Attrs["event_id"] != seen[0].Attrs["event_id"] ||
		rows[0].Attrs[alsoEndedKey] != "test.parent timeout" {
		t.Fatalf("promotion: rows=%+v latest=%d latestError=%d badge=%d rolled=%d", rows, latest, latestError, badge, rolled)
	}
	if seen[0].Level != "WARN" || seen[0].Attrs[alsoEndedKey] != "" {
		t.Fatalf("promotion mutated prior snapshot: %+v", seen)
	}
	_, outer := StartUnit(ctx, log, UnitSpec{Kind: "test.outer", Module: seam.ModuleDiag})
	outer.SetOutcome(seam.UnitOutcomeFailed)
	outer.SetEffect(seam.EffectUnknown)
	outer.SetCauseFrom(parent.FailureRef())
	outer.End(nil)
	rows, latestAgain, _, badge, _ := ring.Snapshot(latest, 10)
	all, _, _, totalBadge, rolled := ring.Snapshot(0, 10)
	if len(rows) != 0 || latestAgain != latest || badge != 0 || len(all) != 2 || totalBadge != 1 || rolled != 0 ||
		all[0].Attrs[alsoEndedKey] != "test.parent timeout; test.outer failed" || all[1].Message != "intervening warning" {
		t.Fatalf("repeat fold: rows=%+v latest=%d badge=%d all=%+v totalBadge=%d rolled=%d", rows, latestAgain, badge, all, totalBadge, rolled)
	}

	replay := NewRing()
	if err := replay.seedPreviousBytes(buf.Bytes(), "json", time.Time{}); err != nil {
		t.Fatal(err)
	}
	previous, previousSeq, _, previousBadge, _ := replay.Snapshot(0, 10)
	if len(previous) != 2 || !previous[0].PreviousSession || previous[0].Level != "ERROR" ||
		previous[0].Attrs[alsoEndedKey] != all[0].Attrs[alsoEndedKey] || previous[1].Message != "intervening warning" || previousSeq != 0 || previousBadge != 0 {
		t.Fatalf("seeded projection: rows=%+v seq=%d badge=%d", previous, previousSeq, previousBadge)
	}
	for _, want := range []struct{ kind, level string }{{"test.child", "WARN"}, {"test.parent", "ERROR"}, {"test.outer", "ERROR"}} {
		var matching int
		for _, line := range strings.Split(buf.String(), "\n") {
			if strings.Contains(line, `"unit_kind":"`+want.kind+`"`) && strings.Contains(line, `"level":"`+want.level+`"`) {
				matching++
			}
		}
		if matching != 1 {
			t.Fatalf("want exactly one original %s event at %s, got %d:\n%s", want.kind, want.level, matching, buf.String())
		}
	}
}

func TestFoldPromotionDoesNotEvictFromAFullRing(t *testing.T) {
	ring, log, _ := ringFor(t)
	ctx, parent := StartUnit(context.Background(), log, UnitSpec{Kind: "test.capacity.parent", Module: seam.ModuleDiag})
	_, child := StartUnit(ctx, log, UnitSpec{Kind: "test.capacity.child", Module: seam.ModuleDiag})
	child.SetOutcome(seam.UnitOutcomeSuperseded)
	child.SetEffect(seam.EffectUnknown)
	child.SetCause(seam.Cause{Source: "test", Type: "connection_timeout"})
	child.End(nil)
	for range CurrentRingCapacity - 1 {
		ring.Add(Entry{Level: "WARN"})
	}

	parent.SetOutcome(seam.UnitOutcomeTimeout)
	parent.SetCauseFrom(child.FailureRef())
	parent.End(nil)
	rows, latest, _, badge, rolled := ring.Snapshot(0, TotalRingCapacity)
	if len(rows) != CurrentRingCapacity || latest != CurrentRingCapacity+1 || rolled != 0 ||
		badge != 1 || rows[0].Level != "ERROR" || rows[len(rows)-1].Seq != 2 {
		t.Fatalf("full ring: len=%d latest=%d badge=%d rolled=%d", len(rows), latest, badge, rolled)
	}

	ring.Add(Entry{Level: "WARN"})
	rows, _, _, badge, rolled = ring.Snapshot(0, TotalRingCapacity)
	if len(rows) != CurrentRingCapacity || rolled != 1 || badge != 1 ||
		rows[1].Level != "ERROR" || rows[len(rows)-1].Seq != 3 {
		t.Fatalf("after eviction: len=%d badge=%d rolled=%d", len(rows), badge, rolled)
	}
}
