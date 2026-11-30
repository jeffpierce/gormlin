package dag

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A recovery that restored a child assignment and then failed (the read-back
// or the run save) keeps that write: partial/committed with the failure's
// cause, not failed/none. A create that may have landed is unknown. Real logger.
func TestFailedRecoveryKeepsRestoredAssignment(t *testing.T) {
	readBack := errors.New("synthetic attempt read-back failure")
	for _, tc := range []struct {
		name            string
		rec             recoveryWrites
		outcome, effect string
	}{
		{"assignment restored, then failure", recoveryWrites{assignments: 1}, "partial", "committed"},
		{"assignment create may have landed", recoveryWrites{uncertain: true}, "failed", "unknown"},
		{"nothing written", recoveryWrites{}, "failed", "none"},
	} {
		log, _, read := realDiagLogger(t, slog.LevelInfo)
		func() {
			_, u := startDAGUnit(context.Background(), log, unitAdmissionRecover)
			err := error(readBack)
			defer u.End(&err)
			tc.rec.count(u)
			tc.rec.settle(u, err)
		}()
		lines := unitLines(read(), unitAdmissionRecover)
		if len(lines) != 1 {
			t.Fatalf("%s: lines=%d", tc.name, len(lines))
		}
		l := lines[0]
		cause, _ := l["cause"].(map[string]any)
		counts, _ := l["counts"].(map[string]any)
		if l["outcome"] != tc.outcome || l["effect_state"] != tc.effect || l["level"] != "ERROR" || cause["detail"] != readBack.Error() ||
			counts["child_assignments_restored"] != float64(tc.rec.assignments) {
			t.Errorf("%s: %v", tc.name, l)
		}
		if testing.Verbose() {
			t.Logf("%s: level=%v outcome=%v effect=%v counts=%v cause=%v", tc.name, l["level"], l["outcome"], l["effect_state"], counts, cause["detail"])
		}
	}
}

// A saved offer_failed record counts as a failed offer, not an offered
// worktree, and the pass that saved it ends partial with its cause. Real run
// write (offerFinishedWorktreesCounted, no offer authority) and logger.
func TestRecordedOfferFailureIsNotAnOffer(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	log, _, read := realDiagLogger(t, slog.LevelInfo)
	s := &Store{homes: h, log: log}
	task := &taskDoc{ID: "task", Key: "task", Current: "attempt", Attempts: []*attemptDoc{{ID: "attempt", State: "completed", Admission: &seam.ChildAdmission{}, Worktree: &worktreeDoc{State: "active", Branch: "branch", Path: t.TempDir()}}}}
	run := &runDoc{RunID: "run", Principal: "principal", State: "running", CreatedAt: now(), WorktreeBase: &gitworktree.Base{Repo: t.TempDir(), Commit: "base"}, Tasks: []*taskDoc{task}}
	if err = s.insert(run); err != nil {
		t.Fatal(err)
	}
	ctx, u := startDAGUnit(context.Background(), log, unitReconcile)
	offers, err := s.offerFinishedWorktreesCounted(ctx, "run")
	if err != nil || offers.saved != 0 || offers.failed != 1 {
		t.Fatalf("offer counts %+v err %v", offers, err)
	}
	u.Count("worktrees_offered", int64(offers.saved))
	u.Count("worktree_offers_failed", int64(offers.failed))
	endCleanPass(u, passCommitted(false, false, offers), offers)
	u.End(&err)
	lines := unitLines(read(), unitReconcile)
	if len(lines) != 1 {
		t.Fatalf("pass lines=%d", len(lines))
	}
	l := lines[0]
	cause, _ := l["cause"].(map[string]any)
	counts, _ := l["counts"].(map[string]any)
	if l["outcome"] != "partial" || l["effect_state"] != "committed" || cause["type"] != causeOfferAuthority ||
		counts["worktrees_offered"] != float64(0) || counts["worktree_offers_failed"] != float64(1) {
		t.Fatalf("pass line: %v", l)
	}
	if testing.Verbose() {
		t.Logf("level=%v outcome=%v effect=%v counts=%v cause=%v", l["level"], l["outcome"], l["effect_state"], counts, cause["type"])
	}
}
