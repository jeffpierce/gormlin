package dag

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPolishSweepRemovesOnlyReproducibleUntrackedOutput(t *testing.T) {
	for _, dirty := range []bool{false, true} {
		t.Run(fmt.Sprintf("non_output_work=%v", dirty), func(t *testing.T) {
			f := newCleanupFixture(t, "untracked-output", "failed", "offered")
			t.Cleanup(func() {
				if err := f.homes.Close(); err != nil {
					t.Error(err)
				}
			})
			agePolishSweepFixture(t, f, "untracked-output")
			out := filepath.Join(f.worktree.Path, "out")
			if err := os.Mkdir(out, 0o700); err != nil {
				t.Fatal(err)
			}
			cleanupWrite(t, filepath.Join(out, "build.bin"), "reproducible")
			if dirty {
				cleanupWrite(t, filepath.Join(f.worktree.Path, "stay.txt"), "unsaved")
			}
			if err := f.store.SweepWorktrees(context.Background(), 24*time.Hour, "test"); err != nil {
				t.Fatal(err)
			}
			if f.hasPath() != dirty {
				t.Fatalf("checkout exists=%v, want %v; %s", f.hasPath(), dirty, f.logText)
			}
			if dirty && !exists(filepath.Join(out, "build.bin")) {
				t.Fatal("build output removed from a checkout that was retained for unsaved work")
			}
		})
	}
}

func TestPolishSweepOutputLinkDoesNotTouchItsTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows reparse points are covered by the real junction witnesses")
	}
	f := newCleanupFixture(t, "untracked-output-link", "failed", "offered")
	t.Cleanup(func() {
		if err := f.homes.Close(); err != nil {
			t.Error(err)
		}
	})
	agePolishSweepFixture(t, f, "untracked-output-link")
	target := t.TempDir()
	canary := filepath.Join(target, "canary.txt")
	cleanupWrite(t, canary, "unrelated data")
	out := filepath.Join(f.worktree.Path, "out")
	if err := os.Mkdir(out, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(out, "link")); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SweepWorktrees(context.Background(), 24*time.Hour, "test"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(canary); string(got) != "unrelated data" || err != nil {
		t.Fatalf("outside target was touched: %q %v", got, err)
	}
	if f.hasPath() {
		t.Fatalf("checkout with only the output link was retained: %s", f.logText)
	}
}

func agePolishSweepFixture(t *testing.T, f *cleanupFixture, id seam.OpaqueID) {
	t.Helper()
	if err := f.store.mutate(id, func(r *runDoc) error {
		r.EndedAt = time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339Nano)
		r.touch()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPolishSweepRechecksAgeUnderCommandFence(t *testing.T) {
	f := newCleanupFixture(t, "age-change", "failed", "offered")
	t.Cleanup(func() {
		if err := f.homes.Close(); err != nil {
			t.Error(err)
		}
	})
	changeEndedAt := func(ago time.Duration) {
		t.Helper()
		if err := f.store.mutate("age-change", func(r *runDoc) error {
			r.EndedAt = time.Now().Add(-ago).UTC().Format(time.RFC3339Nano)
			r.touch()
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	changeEndedAt(48 * time.Hour)
	f.store.SetWorktreeCleanupReview(cleanupReviewGate(false))
	f.store.SetCommandJobActivityReader(cleanupActivityReader{onFence: func() { changeEndedAt(time.Hour) }})
	if err := f.store.SweepWorktrees(context.Background(), 24*time.Hour, "test"); err != nil {
		t.Fatal(err)
	}
	if !f.hasPath() || !strings.Contains(f.logText.String(), "cause=review_proposal_unreleased") {
		t.Fatalf("recent checkout of open review was not retained: %s", f.logText)
	}
}

func TestPolishSweepHeldCandidatesDoNotStarveTheOldest(t *testing.T) {
	f := newAgeFixture(t)
	t.Cleanup(func() {
		if err := f.store.homes.Close(); err != nil {
			t.Error(err)
		}
	})
	old, _, _ := f.add("oldest-removable", ageRun{run: "completed", task: "completed", attempt: "completed", ended: 48 * time.Hour})
	// These newer checkouts are retained for unsaved work. Looking at them
	// should not consume the only budget or starve the older removable run.
	for i := 0; i < 65; i++ {
		if err := writePolishSweepCandidate(f, fmt.Sprintf("held-%03d", i), "retained_dirty"); err != nil {
			t.Fatal(err)
		}
	}
	f.sweep()
	if exists(old) {
		t.Fatal("older removable checkout was starved by retained candidates")
	}
	for _, want := range []string{"runs_seen=66", "candidates_processed=66", "candidates_remaining=0", "removal_attempts=1", "candidate_limit_hit=false"} {
		if !strings.Contains(f.receipt(), want) {
			t.Errorf("receipt missing %q: %s", want, f.receipt())
		}
	}
	rows := f.logText.String()
	removed, kept := strings.Index(rows, "DAG terminal worktree removed"), strings.Index(rows, "DAG startup kept worktree already retained")
	if removed < 0 || kept < removed {
		t.Fatalf("oldest removable checkout was not processed before newer held ones: %s", rows)
	}
}

func TestPolishSweepRemovalBudgetStopsBeforeTheNextCheckout(t *testing.T) {
	f := newAgeFixture(t)
	t.Cleanup(func() {
		if err := f.store.homes.Close(); err != nil {
			t.Error(err)
		}
	})
	f.store.SetWorktreeCleanupReview(cleanupReviewGate(true))
	old := ageRun{run: "completed", task: "completed", attempt: "completed", ended: 48 * time.Hour}
	first, _, _ := f.add("first-removal", old)
	second, _, _ := f.add("last-removal", old)
	st := newSweepState()
	st.removalAttempts = maxSweepRemovals - 1
	for _, id := range []seam.OpaqueID{"first-removal", "last-removal"} {
		if err := f.store.cleanupTerminalRunWith(f.ctx, id, st); err != nil {
			t.Fatal(err)
		}
	}
	if exists(first) || !exists(second) || !st.removalLimitHit() || st.removalAttempts != maxSweepRemovals {
		t.Fatalf("removal budget not enforced: first=%v second=%v count=%d", exists(first), exists(second), st.removalAttempts)
	}
}

func TestPolishSweepRemovalRetriesDoNotStarveNewerCheckout(t *testing.T) {
	f := newAgeFixture(t)
	t.Cleanup(func() {
		if err := f.store.homes.Close(); err != nil {
			t.Error(err)
		}
	})
	old := ageRun{run: "completed", task: "completed", attempt: "completed", ended: 72 * time.Hour}
	locked := map[string]bool{}
	for i := 0; i < 22; i++ {
		path, _, _ := f.add(fmt.Sprintf("old-stuck-%02d", i), old)
		locked[path] = true
	}
	newer, _, _ := f.add("newer-removable", ageRun{run: "completed", task: "completed", attempt: "completed", ended: 48 * time.Hour})
	calls := 0
	f.store.removeWorktree = func(ctx context.Context, log *slog.Logger, repo, path string) error {
		if locked[path] {
			calls++
			return errors.New("simulated locked checkout")
		}
		return gitworktree.Remove(ctx, log, repo, path)
	}
	f.sweep()
	if exists(newer) || calls != 66 || !strings.Contains(f.receipt(), "removal_attempts=23 ") ||
		!strings.Contains(f.receipt(), "candidate_limit_hit=false") {
		t.Fatalf("newer checkout starved or retries miscounted: exists=%v locked calls=%d %s", exists(newer), calls, f.receipt())
	}
}

func TestPolishSweepNeverStuckFirstAtRemovalCap(t *testing.T) {
	f := newAgeFixture(t)
	t.Cleanup(func() {
		if err := f.store.homes.Close(); err != nil {
			t.Error(err)
		}
	})
	stuck := map[string]bool{}
	for i := 0; i < maxSweepRemovals; i++ {
		id := fmt.Sprintf("stale-pending-%02d", i)
		path, _, _ := f.add(id, ageRun{run: "completed", task: "completed", attempt: "completed", ended: 72 * time.Hour})
		stuck[path] = true
	}
	old, _, _ := f.add("fresh-old", ageRun{run: "completed", task: "completed", attempt: "completed", ended: 48 * time.Hour})
	newer, _, _ := f.add("fresh-new", ageRun{run: "completed", task: "completed", attempt: "completed", ended: 36 * time.Hour})
	// The first mutation loads the registry, so seed every run file first.
	for i := 0; i < maxSweepRemovals; i++ {
		id := fmt.Sprintf("stale-pending-%02d", i)
		if err := f.store.mutate(seam.OpaqueID(id), func(run *runDoc) error {
			wt := run.Tasks[0].Attempts[0].Worktree
			wt.State, wt.StuckSince = "cleanup_pending", run.EndedAt
			run.touch()
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	var started []string
	f.store.removeWorktree = func(ctx context.Context, log *slog.Logger, repo, path string) error {
		started = append(started, path)
		if stuck[path] {
			return errors.New("simulated locked checkout")
		}
		return gitworktree.Remove(ctx, log, repo, path)
	}
	f.sweep()
	if exists(old) || exists(newer) || len(started) < 3 || started[0] != old || started[1] != newer || !stuck[started[2]] ||
		!strings.Contains(f.receipt(), "candidate_limit_hit=true") {
		t.Fatalf("fresh checkouts did not lead: old=%v newer=%v calls=%d %s", exists(old), exists(newer), len(started), f.receipt())
	}
}

func TestPolishSweepPruneWarnsAfterThirtySecondsEvenBeforeThirdFailure(t *testing.T) {
	var rows strings.Builder
	s := &Store{log: slog.New(slog.NewTextHandler(&rows, nil))}
	st := newSweepState()
	repo := t.TempDir()
	st.tally.repos[repo] = true
	at := time.Unix(100, 0)
	clock := func() time.Time { return at }
	s.finishSweep(context.Background(), st, clock)
	delete(st.tally.repos, repo)
	at = at.Add(time.Minute)
	s.finishSweep(context.Background(), st, clock)
	s.finishSweep(context.Background(), st, clock)
	cleanupGit(t, repo, "init", "--quiet", "-b", "main")
	s.finishSweep(context.Background(), st, clock)
	s.finishSweep(context.Background(), st, clock)
	var levels []string
	for _, line := range strings.Split(rows.String(), "\n") {
		if strings.Contains(line, "git worktree prune failed") {
			levels = append(levels, strings.Fields(line)[1])
		}
	}
	if strings.Join(levels, ",") != "level=INFO,level=WARN,level=INFO" ||
		strings.Count(rows.String(), "git worktree prune recovered") != 1 {
		t.Fatalf("incorrect elapsed prune streak: %s", rows.String())
	}
}

func TestPolishSweepPruneWarnsThirdFailureAndRecoversOnce(t *testing.T) {
	var rows strings.Builder
	s := &Store{log: slog.New(slog.NewTextHandler(&rows, nil))}
	st := newSweepState()
	repo := t.TempDir()
	st.tally.repos[repo] = true
	for i := 0; i < 4; i++ {
		s.finishSweep(context.Background(), st, func() time.Time { return time.Unix(100, 0) })
		delete(st.tally.repos, repo)
	}
	cleanupGit(t, repo, "init", "--quiet", "-b", "main")
	s.finishSweep(context.Background(), st, time.Now)
	s.finishSweep(context.Background(), st, time.Now)
	failure, recovered := "git worktree prune failed", "git worktree prune recovered"
	var levels []string
	for _, line := range strings.Split(rows.String(), "\n") {
		if strings.Contains(line, failure) {
			level := strings.Fields(line)[1]
			levels = append(levels, level)
			if !strings.Contains(line, "not a git repository") {
				t.Errorf("prune log lost its cause: %s", line)
			}
		}
	}
	if strings.Join(levels, ",") != "level=INFO,level=INFO,level=WARN,level=INFO" ||
		strings.Count(rows.String(), recovered) != 1 || !strings.Contains(rows.String(), "failures=4") {
		t.Fatalf("incorrect prune streak: %s", rows.String())
	}
}

// Declared here so the cap test can use a real jobs store with no checkouts.
func writePolishSweepCandidate(f *ageFixture, id, worktreeState string) error {
	r := &runDoc{RunID: seam.OpaqueID(id), State: "completed", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Tasks: []*taskDoc{{ID: "task", State: "completed", Attempts: []*attemptDoc{{
			ID: "attempt", State: "completed", Worktree: &worktreeDoc{State: worktreeState},
		}}}}}
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return f.store.homes.Jobs.Write(jobfiles.Job{ID: id, Kind: kindDAG, State: jobfiles.StateDone, CreatedAt: time.Now().UTC(), Body: body})
}
