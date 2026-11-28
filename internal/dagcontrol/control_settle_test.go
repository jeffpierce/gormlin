package dagcontrol

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// settleOne ends one synthetic dag.control unit through settleControl and
// returns the record the logger wrote.
func settleOne(t *testing.T, out seam.DAGMutation, err error, stopping bool, d stopDelivery) string {
	t.Helper()
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	func() {
		_, unit := diag.StartUnit(context.Background(), log, diag.UnitSpec{Kind: unitDAGControl, Module: seam.ModuleDAG})
		defer unit.End(&err)
		settleControl(unit, out, err, stopping, d)
	}()
	line := strings.TrimSpace(buf.String())
	if strings.Count(line, "\n") != 0 {
		t.Fatalf("want one record, got:\n%s", line)
	}
	t.Logf("emitted: %s", line)
	return line
}

func requireFields(t *testing.T, line string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(line, w) {
			t.Fatalf("event lacks %q: %s", w, line)
		}
	}
}

// A fence that was not saved is partial only when this call asked a child to
// stop; a repeat the store answered with an already_* disposition is never a
// new commit.
func TestControlKeepsDeliveryAndFenceApart(t *testing.T) {
	saveErr := errors.New("synthetic fence save failure")
	for _, path := range []string{stopPathStartupFence, stopPathNoChildTarget} {
		line := settleOne(t, seam.DAGMutation{}, saveErr, true, stopDelivery{path: path})
		requireFields(t, line, "outcome=failed", "effect_state=unknown", "child_delivery=none", "fence=not_saved", "remedy=")
		if strings.Contains(line, "outcome=partial") {
			t.Fatalf("%s claimed partial delivery: %s", path, line)
		}
	}
	line := settleOne(t, seam.DAGMutation{}, saveErr, true, stopDelivery{path: stopPathActFirst, started: 2})
	requireFields(t, line, "outcome=partial", "effect_state=unknown", "child_delivery=requested", "fence=not_saved")
	line = settleOne(t, seam.DAGMutation{}, saveErr, true, stopDelivery{path: stopPathActFirst})
	requireFields(t, line, "outcome=failed", "child_delivery=already_in_flight", "fence=not_saved")

	for _, disposition := range []string{"already_terminal", "already_stopping", "already_cancelling"} {
		line = settleOne(t, seam.DAGMutation{Disposition: disposition}, nil, true, stopDelivery{path: stopPathNoChildTarget})
		requireFields(t, line, "outcome=noop", "effect_state=none", "fence=already_recorded", "disposition="+disposition)
	}
	line = settleOne(t, seam.DAGMutation{Disposition: "already_stopping"}, nil, true, stopDelivery{path: stopPathActFirst, started: 1})
	requireFields(t, line, "outcome=completed", "effect_state=observed", "child_delivery=requested", "fence=already_recorded")
	line = settleOne(t, seam.DAGMutation{Disposition: "cancel_requested"}, nil, true, stopDelivery{path: stopPathActFirst, started: 1})
	requireFields(t, line, "outcome=completed", "effect_state=committed", "fence=saved")
	line = settleOne(t, seam.DAGMutation{Disposition: "retried"}, nil, false, stopDelivery{})
	requireFields(t, line, "outcome=completed", "effect_state=committed")
	if strings.Contains(line, "child_delivery") || strings.Contains(line, "fence=") {
		t.Fatalf("a retry wrote stop fields: %s", line)
	}
}
