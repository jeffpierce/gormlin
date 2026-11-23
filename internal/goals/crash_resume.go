package goals

import (
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// crashResumeRecord is a goal's lifetime record of the one automatic resume a
// boot gives it after Gormlin crashed while it was active: resume once, then
// block. Count never goes down; OwedAt is the boot that granted the resume,
// and the continuation is owed while no decision has been recorded since.
type crashResumeRecord struct {
	Count            int           `json:"crash_resume_count"`
	OwedAt           time.Time     `json:"owed_at"`
	PriorDecision    string        `json:"prior_decision,omitempty"`
	PriorOperationID seam.OpaqueID `json:"prior_operation_id,omitempty"`
}

// crashRepeatCause is the blocker cause of a goal crash-cut a second time.
const crashRepeatCause = "Gormlin ended unexpectedly (a crash) again while this goal was active. " +
	"It already used its one automatic resume after a crash, so it waits for Resume."

// restartClaim is the one continuation a boot owes an active goal whose turn
// the previous process cut off: by its orderly shutdown, or by a crash.
type restartClaim struct {
	At          time.Time
	OperationID seam.OpaqueID
	Crash       bool
}

// crashResumeOwed reports the crash resume a boot granted before bootedAt
// that no decision has taken up yet.
func crashResumeOwed(g *goal, bootedAt time.Time) (restartClaim, bool) {
	c := g.body.CrashResume
	if g.body.State != seam.GoalActive || !crashResumePending(g) || !c.OwedAt.Before(bootedAt) {
		return restartClaim{}, false
	}
	return restartClaim{At: c.OwedAt, OperationID: c.PriorOperationID, Crash: true}, true
}

// settleCrashCutAtBoot decides, at boot, an active goal whose last decision is
// not the previous process's orderly-shutdown interruption. A goal parked on
// child work (no turn running, so no turn to cut) after a previous session
// known to have ended cleanly is kept active as it is: the check-in loop picks
// it up and its crash resume is not spent. Otherwise that process died without
// recording an interruption, so it crashed. The first crash keeps the goal active
// and owes it one continuation (the check-in starts it, telling the agent the
// run ended unexpectedly); a crash after that resume was used blocks it. A
// resume granted by an earlier boot and not yet taken stays owed. It reports
// whether the goal record changed.
func settleCrashCutAtBoot(g *goal, now time.Time, previous PreviousExit, log *slog.Logger) bool {
	prior, priorOp := "none", seam.OpaqueID("")
	if n := len(g.body.Decisions); n > 0 {
		prior, priorOp = g.body.Decisions[n-1].Outcome, g.body.Decisions[n-1].BoundaryOperationID
	}
	before := 0
	if g.body.CrashResume != nil {
		before = g.body.CrashResume.Count
	}
	receipt := func(outcome, effect string, after int) {
		log.Info("goal crash boot decision", "module", "goals", "receipt", true, "goal_id", g.id(), "goal_revision", g.revision(),
			"prior_decision", prior, "prior_operation_id", priorOp, "crash_resume_count_before", before,
			"crash_resume_count_after", after, "outcome", outcome, "state", g.body.State,
			"previous_clean_exit", previous.cleanLabel(), "previous_restart_requested", previous.RestartRequested,
			"previous_session_id", previous.SessionID, "effect", effect)
	}
	_, parked := parkedSince(g)
	if _, _, waiting := providerRetryAt(g); waiting {
		parked = true // waiting out a provider failure: no turn running either, the check-in loop retries it
	}
	switch {
	case before > 0 && crashResumePending(g):
		receipt("kept_crash_resume_pending", "the crash resume an earlier boot granted was not taken yet; the goal stays active and is continued once", before)
		return false
	case previous.Known && previous.Clean && parked:
		receipt("kept_parked_clean_exit", "the previous run ended cleanly while this goal was parked on child work with no turn running; the goal stays active, the check-in continues it, and its crash resume is not spent", before)
		return false
	case before == 0:
		g.body.CrashResume = &crashResumeRecord{Count: 1, OwedAt: now, PriorDecision: prior, PriorOperationID: priorOp}
		receipt("resumed_after_crash", "the previous run ended without an orderly shutdown; the goal stays active and its agent takes one turn to check its state and continue", 1)
		return true
	default:
		blockInterrupted(g, crashRepeatCause)
		receipt("blocked_second_crash", "the goal already used its one automatic resume after a crash; it waits for Resume", before)
		return true
	}
}

// crashResumePending reports a granted crash resume no decision followed.
func crashResumePending(g *goal) bool {
	c := g.body.CrashResume
	if c == nil || c.OwedAt.IsZero() {
		return false
	}
	n := len(g.body.Decisions)
	return n == 0 || g.body.Decisions[n-1].RecordedAt.Before(c.OwedAt)
}
