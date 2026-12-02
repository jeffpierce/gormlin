package dag

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxListedPaths bounds the kept_dirty list in the receipt; the count is always exact.
const maxListedPaths = 50

// maxSweepCandidates bounds how many settled runs one pass can offer and recheck.
const maxSweepCandidates = 64

// sweepTally is what one worktree pass did, for its one receipt.
type sweepTally struct {
	removed, removedOpenReview, keptRecent, skippedUnsettled, stuck int
	bytesFreed                                                      int64
	keptDirty                                                       []string
	kept                                                            map[string]int // other keep causes
	openReview                                                      map[seam.OpaqueID]bool
	repos, runDirs                                                  map[string]bool // where a checkout was removed: prune once, drop the empty run folder
}

// accounted is how many kept checkouts the tally already names a cause for.
func (t *sweepTally) accounted() int {
	n := len(t.keptDirty) + t.stuck
	for _, c := range t.kept {
		n += c
	}
	return n
}

func newSweepTally() *sweepTally {
	return &sweepTally{kept: map[string]int{}, openReview: map[seam.OpaqueID]bool{}, repos: map[string]bool{}, runDirs: map[string]bool{}}
}

// SweepWorktrees is the one worktree cleanup pass, at startup after review load
// and every few hours (cmd/gormlin/worktree_sweep.go). It removes the clean
// checkouts of DAG runs that ended (completed, failed, or stopped and fully
// settled), keeping every branch. maxAge > 0 is the age policy: a run that
// ended at least maxAge ago loses its clean checkouts even with an open review
// changeset or ignored files (node_modules, build output); a younger one keeps
// the older rules (only released reviews, only known build output). A run that
// is running, held, stopping or not settled is never touched. One INFO receipt.
func (s *Store) SweepWorktrees(ctx context.Context, maxAge time.Duration, trigger string) error {
	started := time.Now()
	jobs, err := s.jobs()
	if err != nil {
		return err
	}
	rows, err := jobs.ListRetainedStrict(kindDAG)
	if err != nil {
		return err
	}
	st := newSweepState()
	st.ageAt, st.maxAge = started, maxAge
	deferred, seen, processed := 0, 0, 0
	var candidates []*runDoc
	for _, job := range rows {
		seen++
		if err := ctx.Err(); err != nil {
			return err
		}
		run, err := decodeRun(job)
		if err != nil {
			return fmt.Errorf("dag: worktree sweep could not read run %s: %w", job.ID, err)
		}
		if !terminalRunForCleanup(run) || !settledRun(run) {
			st.tally.skippedUnsettled += liveWorktrees(run)
			s.logLiveRunWorktrees(ctx, run)
			continue
		}
		if liveWorktrees(run) == 0 {
			continue
		}
		if ended, source := runEndedAt(run); maxAge > 0 && !ended.IsZero() && started.Sub(ended) >= maxAge {
			s.log.DebugContext(ctx, "DAG worktree sweep: run past the age policy", "module", "dag", "run_id", run.RunID, "run_state", run.State, "ended_at", ended, "ended_at_source", source)
		}
		candidates = append(candidates, run)
	}
	// Newest first: a run started inside another run's worker checkout is always
	// newer than that run, so its own checkouts are settled before the checkout
	// it lived in is judged.
	sort.SliceStable(candidates, func(i, j int) bool {
		if a, b := parseTime(candidates[i].CreatedAt), parseTime(candidates[j].CreatedAt); !a.Equal(b) {
			return a.After(b)
		}
		return candidates[i].RunID > candidates[j].RunID
	})
	for _, run := range candidates {
		if processed == maxSweepCandidates {
			break
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		processed++
		// A crash may have left a completed attempt's offer at "active". Finish
		// the snapshot/offer before cleanup can remove the folder it reads.
		if err := s.offerFinishedWorktrees(ctx, run.RunID); err != nil {
			deferred++
			s.log.InfoContext(ctx, "DAG startup worktree offer deferred", "module", "dag", "run_id", run.RunID, "cause", err.Error())
			continue
		}
		accounted := st.tally.accounted()
		if err := s.cleanupTerminalRunWith(ctx, run.RunID, st); err != nil {
			deferred++
			s.log.InfoContext(ctx, "DAG startup worktree cleanup deferred", "module", "dag", "run_id", run.RunID, "cause", err.Error())
		}
		if after, err := s.copyRun(run.RunID); err == nil {
			left := liveWorktrees(after)
			if !st.isAged(after) {
				st.tally.keptRecent += left
			} else if other := left - (st.tally.accounted() - accounted); other > 0 {
				// kept by a gate that logged its own cause: a nested run, a command job, a registration mismatch, a deferred error
				st.tally.kept["gate_see_log"] += other
			}
		}
	}
	s.finishSweep(ctx, st)
	if len(st.residuals) > 0 {
		paths := make([]string, 0, len(st.residuals))
		for path := range st.residuals {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		s.log.InfoContext(ctx, "DAG startup found unregistered worktree residuals", "module", "dag", "count", len(paths), "paths", paths, "cause", "not_removed_without_exact_git_registration")
	}
	t := st.tally
	listed := t.keptDirty
	if len(listed) > maxListedPaths {
		listed = listed[:maxListedPaths]
	}
	s.log.InfoContext(ctx, "DAG worktree sweep complete", "module", "dag", "receipt", true, "trigger", trigger,
		"delete_after_hours", maxAge.Hours(), "runs_seen", seen, "candidates_processed", processed, "candidates_remaining", len(candidates)-processed,
		"candidate_limit", maxSweepCandidates, "candidate_limit_hit", processed < len(candidates), "removed", t.removed, "removed_open_review", t.removedOpenReview,
		"bytes_freed", t.bytesFreed, "kept_dirty_count", len(t.keptDirty), "kept_dirty", listed, "kept_recent", t.keptRecent,
		"skipped_unsettled", t.skippedUnsettled, "kept_other", keptText(t.kept), "stuck", t.stuck,
		"runs_with_deferred_cleanup", deferred, "elapsed_ms", time.Since(started).Milliseconds())
	return nil
}

// finishSweep prunes git's worktree records once per repository that lost a
// checkout this pass, and removes each run folder left empty (os.Remove never
// deletes a folder that still holds anything).
func (s *Store) finishSweep(ctx context.Context, st *sweepState) {
	for repo := range st.tally.repos {
		if err := gitworktree.Prune(ctx, s.log, repo); err != nil {
			s.log.ErrorContext(ctx, "DAG worktree sweep: git worktree prune failed", "module", "dag", "repo", repo, "cause", err.Error(), "effect", "stale worktree records stay until the next pass")
		}
	}
	for dir := range st.tally.runDirs {
		if err := os.Remove(dir); err == nil {
			s.log.DebugContext(ctx, "DAG worktree sweep: empty run folder removed", "module", "dag", "path", dir)
		} else if !os.IsNotExist(err) {
			s.log.DebugContext(ctx, "DAG worktree sweep: run folder kept", "module", "dag", "path", dir, "cause", err.Error())
		}
	}
}

// settledRun: nothing in the run can still act. Every attempt is terminal and
// fully admitted and no hold is open; a stop that never settled (an attempt
// still running after stop_run, gormlin_bugs:547) keeps every checkout.
func settledRun(run *runDoc) bool {
	for _, task := range run.Tasks {
		for _, attempt := range task.Attempts {
			if !terminalAttempt(attempt.State) || attempt.AdmissionPending != nil || activeHold(run, attempt.ID) {
				return false
			}
		}
	}
	return true
}

// liveWorktrees counts the checkouts the run record says still exist.
func liveWorktrees(run *runDoc) int {
	n := 0
	for _, task := range run.Tasks {
		for _, attempt := range task.Attempts {
			if wt := attempt.Worktree; wt != nil && wt.State != "removed" && wt.State != "empty" {
				n++
			}
		}
	}
	return n
}

// runEndedAt is when the run ended, from its record: EndedAt, stamped when it
// became terminal; for runs that ended before that field existed, the latest
// event the record holds (log lines other than the cleanup's own, attempt
// results, reports and holds). Never a file time. Zero when unknown.
func runEndedAt(run *runDoc) (time.Time, string) {
	if t := parseTime(run.EndedAt); !t.IsZero() {
		return t, "ended_at"
	}
	latest := parseTime(run.CreatedAt)
	bump := func(raw string) {
		if t := parseTime(raw); t.After(latest) {
			latest = t
		}
	}
	for _, line := range run.Logs {
		if !strings.HasPrefix(line.Event, "worktree_") {
			bump(line.CreatedAt)
		}
	}
	for _, task := range run.Tasks {
		for _, attempt := range task.Attempts {
			bump(attempt.CreatedAt)
			for _, result := range attempt.Results {
				bump(result.ObservedAt)
			}
			for _, report := range attempt.Reports {
				bump(report.CreatedAt)
			}
		}
	}
	for _, hold := range run.Holds {
		bump(hold.UpdatedAt)
	}
	return latest, "last_run_event"
}

func keptText(kept map[string]int) string {
	causes := make([]string, 0, len(kept))
	for cause := range kept {
		causes = append(causes, cause)
	}
	sort.Strings(causes)
	parts := make([]string, 0, len(causes))
	for _, cause := range causes {
		parts = append(parts, fmt.Sprintf("%s=%d", cause, kept[cause]))
	}
	return strings.Join(parts, ",")
}

// runFolder is the <worktrees root>/<run> folder of a validated checkout path.
func runFolder(path string) string { return filepath.Dir(filepath.Clean(path)) }
