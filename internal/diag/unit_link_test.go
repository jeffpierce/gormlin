package diag

import (
	"context"
	"strings"
	"testing"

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
