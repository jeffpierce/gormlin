package alerts

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// An Admin snapshot can be old by the time the operator clicks a different
// preference. Both assignments must commit without a refresh ceremony.
func TestApplyPreferenceUsesCurrentRevisionForIndependentTargets(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "alerts.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range Migration().SQL {
		if _, err := tx.Exec(ctx, statement); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	store := NewStore(l, nil)
	first := seam.AlertPreferenceCommand{ExpectedRevision: 1, EventKind: seam.AlertTaskHolding, Channel: seam.AlertInApp, Enabled: false}
	second := seam.AlertPreferenceCommand{ExpectedRevision: 1, EventKind: seam.AlertTaskFailed, Channel: seam.AlertInApp, Enabled: false}
	for _, command := range []seam.AlertPreferenceCommand{first, second} {
		receipt, err := store.Apply(ctx, command)
		if err != nil || receipt.Outcome != "applied" {
			t.Fatalf("apply %+v: receipt=%+v err=%v", command, receipt, err)
		}
	}
	revision, err := store.Revision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	preferences, err := store.Preferences(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if revision != 3 || preferenceEnabled(preferences, first.EventKind, first.Channel) || preferenceEnabled(preferences, second.EventKind, second.Channel) {
		t.Fatalf("stale view lost an independent preference: revision=%d prefs=%+v", revision, preferences)
	}

	// A second assignment to the same target is an explicit desired value,
	// serialized with the first by the ledger's writer transaction.
	first.Enabled = true
	if receipt, err := store.Apply(ctx, first); err != nil || receipt.Outcome != "applied" || receipt.ResultingRevision != 4 {
		t.Fatalf("same-target assignment: receipt=%+v err=%v", receipt, err)
	}
	preferences, err = store.Preferences(ctx)
	if err != nil || !preferenceEnabled(preferences, first.EventKind, first.Channel) || preferenceEnabled(preferences, second.EventKind, second.Channel) {
		t.Fatalf("same-target assignment changed other preference: preferences=%+v err=%v", preferences, err)
	}
}
