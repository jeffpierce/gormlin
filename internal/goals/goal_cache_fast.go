package goals

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// The first goal listing of a process used to call jobs.List, which waits for the jobs index: a read of every
// job file in the active folder, 7-8 s at the 2026-11-24 16:32 boot. Every goal read of those seconds (the Board's
// goals list, the send path's goal capture) waited with it: "goal store slow" op=list took_ms 6434-7636.
//
// The goals are few and each has a history sidecar (jobs/<id>.history), which jobfiles lists from a directory
// listing alone. So the first listing reads those goals by id, and the index is only asked afterwards, in the
// background, to confirm nothing was missed (verifyGoalList). Nothing is an error while the index builds.

// fastGoalJobs lists the goal files that have a history sidecar, each read by id. It does not wait for the jobs
// index. A file that cannot be read is logged and left out, as the index build leaves it out.
func (s *Store) fastGoalJobs(jobs *jobfiles.Store) ([]jobfiles.Job, error) {
	ids, err := jobs.ListSidecars(jobfiles.HistoryExt)
	if err != nil {
		return nil, err
	}
	out := make([]jobfiles.Job, 0, len(ids))
	for _, id := range ids {
		job, err := jobs.Read(id)
		switch {
		case jobfiles.IsMissing(err):
		case err != nil:
			s.log.Error("job file unreadable", "module", "goals", "goal_id", id, "error", err.Error(),
				"effect", "goal left out of the goal list until the jobs index confirms it")
		case job.Kind == KindGoal:
			out = append(out, job)
		}
	}
	return out, nil
}

// verifyGoalList asks the jobs index (waiting for it, off every caller's path) for the goal files and adds any
// the sidecar listing missed to the cache: a goal file with no sidecar, which only a goal written before
// sidecars existed and never loaded since can be. It logs what it found either way.
func (s *Store) verifyGoalList(jobs *jobfiles.Store, listed int) {
	started := time.Now()
	full, err := jobs.List(KindGoal)
	if err != nil {
		s.log.Warn("goal list could not be confirmed against the jobs index", "module", "goals", "listed", listed, "cause", err.Error(),
			"effect", "the goals listed without the index stay; a goal with no history sidecar would be missing until the cache is next rebuilt")
		return
	}
	c := &s.cache
	added := 0
	c.mu.Lock()
	if c.jobs != nil {
		for _, job := range full {
			if _, held := c.jobs[job.ID]; !held {
				c.jobs[job.ID] = job
				added++
			}
		}
		if added > 0 {
			c.gen++
		}
	}
	c.mu.Unlock()
	if added > 0 {
		s.log.Warn("goal list was missing goals the jobs index holds", "module", "goals", "listed", listed, "index_goals", len(full), "added", added,
			"effect", "goal reads before this point did not show them; they are in the list now", "elapsed_ms", time.Since(started).Milliseconds())
		return
	}
	s.logEvent("goal list confirmed against the jobs index", "listed", listed, "index_goals", len(full), "wait_ms", time.Since(started).Milliseconds())
}
