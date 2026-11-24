package goals

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// InterruptedBlockerKind names the blocker of a goal that was active when
// Gormlin stopped: no worker survived the restart, so it waits for Resume.
const InterruptedBlockerKind = "interrupted"

// interruptedCause is the cause builds before the crash resume wrote on every
// active goal at boot; the host-shutdown repair below still undoes it.
const interruptedCause = "Gormlin stopped while this goal was active."

// MarkInterruptedAtBoot runs once at startup, before any goal store exists.
// The goal body is the one authority for a goal's state; the job envelope is
// only its listing view, derived on every save. The shared jobs sweep leaves
// goal envelopes alone, and this pass does the goal's own part:
//   - an active goal whose turn the previous process's orderly shutdown cut
//     stays active and is continued once (host_restart.go);
//   - after a confirmed clean exit, parked goals retain their wait and
//     other active goals receive one orderly continuation;
//   - an active goal cut by an unclean or unknown exit follows the crash rule:
//     the first time it stays
//     active and is continued once, a crash after that blocks it with the
//     interrupted kind until the operator resumes it (crash_resume.go);
//   - any other goal keeps its state, and an envelope that disagrees with the
//     body (an older build's sweep relabeled paused goals) is re-derived.
//
// Only goals whose envelope is unfinished are read (the jobs active set lists
// them without reading the jobs folder, which holds hundreds of megabytes of
// finished work). A goal whose envelope is done, failed or cancelled is left
// alone: the goal's own save writes the envelope derived from the body in the
// same file, so such a goal's body is finished too, and nothing here changes a
// finished goal.
//
// A goal file whose body cannot be read is logged with its cause and left as
// it is; the goal store reports the same cause when anything reads it.
func MarkInterruptedAtBoot(h *homes.Homes, previous PreviousExit, log *slog.Logger) (int, error) {
	if log == nil {
		log = slog.Default()
	}
	if h == nil || h.Jobs == nil {
		return 0, fmt.Errorf("goals: authority unavailable")
	}
	jobs, hist := h.Jobs, newHistoryStore(h.Files, log)
	started := time.Now()
	// Only unfinished goals are listed, each whole (jobfiles.ListUnfinished: the
	// jobs active set, no jobs folder read). A goal whose envelope is done,
	// failed or cancelled is not read: see the paragraph above.
	unfinished, err := jobs.ListUnfinished(KindGoal)
	if err != nil {
		return 0, err
	}
	interrupted, now := 0, time.Now().UTC()
	for _, job := range unfinished {
		n, err := settleGoalAtBoot(jobs, hist, job, previous, now, log)
		interrupted += n
		if err != nil {
			return interrupted, err
		}
	}
	log.Info("goals settled at boot", "module", "goals", "unfinished_goals", len(unfinished), "interrupted", interrupted,
		"source", "unfinished_goals_only", "elapsed_ms", time.Since(started).Milliseconds())
	return interrupted, nil
}

// settleGoalAtBoot settles one goal as read from its file and returns 1 when
// it was cut by a crash and is now blocked as interrupted.
func settleGoalAtBoot(jobs *jobfiles.Store, hist *historyStore, job jobfiles.Job, previous PreviousExit, now time.Time, log *slog.Logger) (int, error) {
	g, err := decodeGoal(job)
	if err == nil {
		err = hist.attach(g, false)
	}
	if err != nil {
		log.Error("goal file unreadable at boot", "module", "goals", "goal_id", job.ID, "error", err.Error(), "effect", "goal skipped")
		return 0, nil
	}
	before := g.body.State
	hostCut := lastDecisionInterruptedByHostShutdown(g)
	changed := false
	switch {
	case before == seam.GoalActive && hostCut:
		// The previous process recorded that its own shutdown cut this
		// goal's turn: the goal stays active and the check-in continues it
		// once (host_restart.go). Blocking it here would hand an orderly
		// restart back to a human (gormlin_bugs:137).
		log.Info("goal kept active at boot after host shutdown", "module", "goals", "receipt", true, "goal_id", job.ID,
			"goal_revision", g.revision(), "decision", seam.GoalBoundaryInterruptedByHostShutdown, "outcome", "kept_orderly", "effect", "the goal continues once after boot without a human Resume")
	case before == seam.GoalBlocked && hostCut && g.body.Blocker != nil && g.body.Blocker.Kind == InterruptedBlockerKind:
		// Repair: an earlier boot of a build without the case above blocked
		// a goal whose turn was cut by host shutdown. Restore it to active.
		restoreActive(g)
		changed = true
		log.Info("goal restored to active at boot after host shutdown", "module", "goals", "receipt", true, "goal_id", job.ID,
			"goal_revision", g.revision(), "from_state", before, "repaired_blocker_kind", InterruptedBlockerKind, "effect", "the goal continues once after boot without a human Resume")
	case before == seam.GoalActive:
		changed = settleActiveGoalAtBoot(g, now, previous, log)
	}
	derived, err := g.encode()
	if err != nil {
		return 0, err
	}
	// A goal file that still holds its history inline is moved to the sidecar here, once, while nothing else runs.
	if !changed && derived.State == job.State && derived.Cause == job.Cause && !g.hist.legacy {
		return 0, nil
	}
	if _, err := hist.save(jobs, g); err != nil {
		return 0, err
	}
	if before == seam.GoalActive && !hostCut && lastDecisionInterruptedByHostShutdown(g) {
		latest := g.body.Decisions[len(g.body.Decisions)-1]
		prior, count := "none", 0
		if n := len(g.body.Decisions); n > 1 {
			prior = g.body.Decisions[n-2].Outcome
		}
		if g.body.CrashResume != nil {
			count = g.body.CrashResume.Count
		}
		log.Info("goal orderly boot decision", "module", "goals", "receipt", true,
			"goal_id", g.id(), "goal_revision", g.revision(), "decision_id", latest.DecisionID,
			"prior_decision", prior, "previous_session_id", previous.SessionID,
			"previous_restart_requested", previous.RestartRequested, "crash_resume_count", count,
			"outcome", "continuation_owed", "effect", "the previous host ended cleanly; the goal stays active and continues once")
	}
	if before == seam.GoalActive && g.body.State == seam.GoalBlocked {
		logGoalLine(log, "goal interrupted at boot", before, g.body.State, "goal_id", job.ID, "goal_revision", g.revision(),
			"from_state", before, "state", g.body.State, "blocker_kind", g.body.Blocker.Kind, "blocker_cause", g.body.Blocker.Cause, "envelope_state", derived.State)
		return 1, nil
	}
	if !changed {
		log.Info("goal job envelope re-derived from goal state", "module", "goals", "goal_id", job.ID,
			"goal_state", before, "from_envelope_state", job.State, "envelope_state", derived.State)
	}
	return 0, nil
}
