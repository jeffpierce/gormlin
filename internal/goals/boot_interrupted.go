package goals

import (
	"log/slog"
	"time"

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
		if before == seam.GoalActive {
			g.body.State = seam.GoalBlocked
			g.body.Blocker = &seam.GoalBlocker{Kind: InterruptedBlockerKind, Cause: interruptedCause}
			at := time.Now().UTC()
			observed := g.revision()
			revision := g.commitRevision(at)
			g.body.Receipts = append(g.body.Receipts, seam.GoalReceipt{
				ReceiptID: seam.NewOpaqueID(), CommandID: seam.NewOpaqueID(), GoalID: g.id(),
				Revision: revision, State: seam.GoalBlocked, Action: seam.GoalBoundaryAction,
				Actor: seam.GoalActorSystem, ObservedGoalRevision: observed, CreatedAt: at, Cancellation: "not_requested",
			})
		}
		derived, err := g.encode()
		if err != nil {
			return interrupted, err
		}
		if before != seam.GoalActive && derived.State == job.State && derived.Cause == job.Cause {
			continue
		}
		if err := jobs.Write(derived); err != nil {
			return interrupted, err
		}
		if before == seam.GoalActive {
			interrupted++
			logGoalLine(log, "goal interrupted at boot", before, g.body.State, "goal_id", job.ID, "goal_revision", g.revision(),
				"from_state", before, "state", g.body.State, "blocker_kind", InterruptedBlockerKind, "blocker_cause", interruptedCause, "envelope_state", derived.State)
			continue
		}
		log.Info("goal job envelope re-derived from goal state", "module", "goals", "goal_id", job.ID,
			"goal_state", before, "from_envelope_state", job.State, "envelope_state", derived.State)
	}
	return interrupted, nil
}
