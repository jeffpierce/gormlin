package dag

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// One failed offer is one alert. The offer's own event (failed, ERROR) is the
// Recent problems row; the pass that ends partial because of it keeps its
// ERROR event in the file but names the offer's event as cause_event_id, so
// the ring folds it into that row. Real job store, run write and logger.
func TestFailedOfferPagesOnce(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	log, ring, read := realDiagLogger(t, slog.LevelInfo)
	s := &Store{homes: h, log: log}
	task := &taskDoc{ID: "task", Key: "task", Current: "attempt", Attempts: []*attemptDoc{{ID: "attempt", State: "completed", Admission: &seam.ChildAdmission{}, Worktree: &worktreeDoc{State: "active", Branch: "branch", Path: t.TempDir()}}}}
	run := &runDoc{RunID: "run", Principal: "principal", State: "running", CreatedAt: now(), WorktreeBase: &gitworktree.Base{Repo: t.TempDir(), Commit: "base"}, Tasks: []*taskDoc{task}}
	if err = s.insert(run); err != nil {
		t.Fatal(err)
	}
	func() {
		var perr error
		ctx, pass := startDAGUnit(context.Background(), log, unitReconcile)
		defer pass.End(&perr)
		offers, err := s.offerFinishedWorktreesCounted(ctx, "run")
		if err != nil || offers.failed != 1 {
			t.Fatalf("offers %+v err %v", offers, err)
		}
		endCleanPass(pass, true, offers)
	}()
	lines := read()
	offer, passes := unitLines(lines, unitWorktreeOffer), unitLines(lines, unitReconcile)
	if len(offer) != 1 || len(passes) != 1 {
		t.Fatalf("offer lines=%d pass lines=%d", len(offer), len(passes))
	}
	o, p := offer[0], passes[0]
	if o["level"] != "ERROR" || o["outcome"] != "failed" {
		t.Fatalf("offer line: %v", o)
	}
	if p["level"] != "ERROR" || p["outcome"] != "partial" || p[diag.KeyCauseEventID] != o["event_id"] {
		t.Fatalf("pass line: %v (offer event %v)", p, o["event_id"])
	}
	entries, _, _, _, _ := ring.Snapshot(0, 100)
	rows := 0
	for _, e := range entries {
		if diag.CountsForBadge(e) {
			rows++
		}
	}
	if rows != 1 {
		t.Fatalf("Recent problems ERROR rows=%d want 1: %+v", rows, entries)
	}
	if testing.Verbose() {
		t.Logf("offer event=%v level=%v; pass level=%v outcome=%v cause_event_id=%v; ERROR rows=%d", o["event_id"], o["level"], p["level"], p["outcome"], p[diag.KeyCauseEventID], rows)
	}
}
