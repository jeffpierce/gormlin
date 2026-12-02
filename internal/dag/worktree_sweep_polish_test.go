package dag

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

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
			out := filepath.Join(f.worktree.Path, "out")
			if err := os.Mkdir(out, 0o700); err != nil {
				t.Fatal(err)
			}
			cleanupWrite(t, filepath.Join(out, "build.bin"), "reproducible")
			if dirty {
				cleanupWrite(t, filepath.Join(f.worktree.Path, "stay.txt"), "unsaved")
			}
			if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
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
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(canary); string(got) != "unrelated data" || err != nil {
		t.Fatalf("outside target was touched: %q %v", got, err)
	}
	if f.hasPath() {
		t.Fatalf("checkout with only the output link was retained: %s", f.logText)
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

func TestPolishSweepReportsCandidateCap(t *testing.T) {
	f := newAgeFixture(t)
	t.Cleanup(func() {
		if err := f.store.homes.Close(); err != nil {
			t.Error(err)
		}
	})
	// Recent retained attempts exercise the candidate cap without real
	// worktrees or Git processes. Already cleaned runs do not use the budget.
	for i := 0; i < 65; i++ {
		if err := writePolishSweepCandidate(f, fmt.Sprintf("run-%03d", i), "retained_dirty"); err != nil {
			t.Fatal(err)
		}
	}
	if err := writePolishSweepCandidate(f, "already-removed", "removed"); err != nil {
		t.Fatal(err)
	}
	f.sweep()
	for _, want := range []string{"runs_seen=66", "candidates_processed=64", "candidates_remaining=1", "candidate_limit=64", "candidate_limit_hit=true"} {
		if !strings.Contains(f.receipt(), want) {
			t.Errorf("receipt missing %q: %s", want, f.receipt())
		}
	}
}

func TestPolishSweepPruneFailureNamesTheErrorAtErrorLevel(t *testing.T) {
	var rows strings.Builder
	s := &Store{log: slog.New(slog.NewTextHandler(&rows, nil))}
	st := newSweepState()
	repo := t.TempDir()
	st.tally.repos[repo] = true
	s.finishSweep(context.Background(), st)
	if !strings.Contains(rows.String(), "level=ERROR") || !strings.Contains(rows.String(), "git worktree prune failed") ||
		!strings.Contains(rows.String(), "not a git repository") {
		t.Fatalf("prune failure not reported at ERROR with cause: %s", rows.String())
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
