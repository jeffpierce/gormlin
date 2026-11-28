package dagcontrol

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A pass run after the service closed ends cancelled, never completed, whether
// the scan failed under the closed context or returned an empty page.
func TestPassAfterCloseEndsCancelled(t *testing.T) {
	s, out, _ := eventService(t, nil)
	s.Close()
	before := len(out.unitLines(unitDAGPass))
	s.tick("synthetic_after_close")
	lines := out.unitLines(unitDAGPass)
	if len(lines) != before+1 {
		t.Fatalf("want one more dag.pass event, got %d after %d", len(lines), before)
	}
	line := lines[len(lines)-1]
	t.Logf("emitted: %s", line)
	requireFields(t, line, "woken_by=synthetic_after_close", "outcome=cancelled", "cancelled_at=")
	if strings.Contains(line, "outcome=completed") || strings.Contains(line, "runs_held") {
		t.Fatalf("closed pass: %s", line)
	}
}

// A hold cut short by the service closing is not recorded, so it is not
// counted; a pass with an interrupted run ends cancelled with effect unknown.
func TestDiscardedHoldIsNotCounted(t *testing.T) {
	s := &Service{cfg: Config{Logger: slog.New(slog.DiscardHandler)}, holds: map[seam.OpaqueID]holdState{}}
	if s.hold("run-synthetic", "running", "source_reconcile", fmt.Errorf("reconcile: %w", context.Canceled), time.Millisecond) {
		t.Fatal("a cancelled stage was recorded as a hold")
	}
	if len(s.holds) != 0 {
		t.Fatalf("holds = %v", s.holds)
	}
	if !s.hold("run-synthetic", "running", "source_reconcile", errors.New("synthetic reconcile failure"), time.Millisecond) {
		t.Fatal("a failed stage was not recorded")
	}

	settle := func(remaining int, interrupted, cancelled bool) string {
		var buf bytes.Buffer
		log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		_, unit := diag.StartUnit(context.Background(), log, diag.UnitSpec{Kind: unitDAGPass, Module: seam.ModuleDAG})
		settlePass(unit, remaining, interrupted, cancelled)
		unit.End(nil)
		t.Logf("emitted: %s", strings.TrimSpace(buf.String()))
		return buf.String()
	}
	requireFields(t, settle(admissionsPerScan, true, false), "outcome=cancelled", "effect_state=unknown")
	requireFields(t, settle(admissionsPerScan-1, false, true), "outcome=cancelled", "effect_state=committed")
	requireFields(t, settle(admissionsPerScan, false, false), "outcome=completed", "effect_state=observed")
}
