package goals

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// InterruptedBlockerKind names the blocker of a goal that was active when
// Gormlin stopped: no worker survived the restart, so it waits for Resume.
const InterruptedBlockerKind = "interrupted"

const interruptedCause = "Gormlin stopped while this goal was active."

// MarkInterruptedAtBoot runs once at startup, before any goal store exists.
// The goal body is the one authority for a goal's state; the job envelope is
// only its listing view, derived on every save. The shared jobs sweep leaves
// goal envelopes alone, and this pass does the goal's own part:
//   - an active goal has no worker any more, so its body becomes blocked with
//     the interrupted cause (shown until the operator resumes it);
//   - any other goal keeps its state, and an envelope that disagrees with the
//     body (an older build's sweep relabeled paused goals) is re-derived.
//
// A goal file whose body cannot be read is logged with its cause and left as
// it is; the goal store reports the same cause when anything reads it.
func MarkInterruptedAtBoot(jobs *jobfiles.Store, log *slog.Logger) (int, error) {
	if log == nil {
		log = slog.Default()
	}
	list, err := jobs.List(KindGoal)
	if err != nil {
		return 0, err
	}
	interrupted := 0
	for _, job := range list {
		g, err := decodeGoal(job)
		if err != nil {
			log.Error("goal file unreadable at boot", "module", "goals", "goal_id", job.ID, "error", err.Error(), "effect", "goal skipped")
			continue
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
				"goal_revision", g.revision(), "decision", seam.GoalBoundaryInterruptedByHostShutdown, "effect", "the goal continues once after boot without a human Resume")
		case before == seam.GoalBlocked && hostCut && g.body.Blocker != nil && g.body.Blocker.Kind == InterruptedBlockerKind:
			// Repair: an earlier boot of a build without the case above blocked
			// a goal whose turn was cut by host shutdown. Restore it to active.
			restoreActive(g)
			changed = true
			log.Info("goal restored to active at boot after host shutdown", "module", "goals", "receipt", true, "goal_id", job.ID,
				"goal_revision", g.revision(), "from_state", before, "repaired_blocker_kind", InterruptedBlockerKind, "effect", "the goal continues once after boot without a human Resume")
		case before == seam.GoalActive:
			blockInterrupted(g)
			changed = true
		}
		derived, err := g.encode()
		if err != nil {
			return interrupted, err
		}
		if !changed && derived.State == job.State && derived.Cause == job.Cause {
			continue
		}
		if err := jobs.Write(derived); err != nil {
			return interrupted, err
		}
		if before == seam.GoalActive && changed {
			interrupted++
			logGoalLine(log, "goal interrupted at boot", before, g.body.State, "goal_id", job.ID, "goal_revision", g.revision(),
				"from_state", before, "state", g.body.State, "blocker_kind", InterruptedBlockerKind, "blocker_cause", interruptedCause, "envelope_state", derived.State)
			continue
		}
		if changed {
			continue
		}
		log.Info("goal job envelope re-derived from goal state", "module", "goals", "goal_id", job.ID,
			"goal_state", before, "from_envelope_state", job.State, "envelope_state", derived.State)
	}
	return interrupted, nil
}
