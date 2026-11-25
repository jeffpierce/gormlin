package goals

import (
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// crashResumeRecord is a goal's lifetime record of the one automatic resume a
// boot gives it after Gormlin crashed while it was active: resume once, then
// block. Count never goes down; OwedAt is when a boot granted the resume (for
// display), and the continuation is owed while no decision has been appended
// since.
type crashResumeRecord struct {
	Count            int           `json:"crash_resume_count"`
	OwedAt           time.Time     `json:"owed_at"`
	PriorDecision    string        `json:"prior_decision,omitempty"`
	PriorOperationID seam.OpaqueID `json:"prior_operation_id,omitempty"`
	// DecisionsAtGrant is how many decisions the goal had at the grant: a
	// decision appended since takes the resume up (append order, not wall
	// time). Nil on records from older builds, which compare OwedAt.
	DecisionsAtGrant *int `json:"decisions_at_grant,omitempty"`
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
	// OrderedBy names what decided the claim, for its receipt.
	OrderedBy string
}

// crashResumeOwed reports a granted crash resume no decision has taken up
// yet. Grants are made only by the boot settle, so a pending one is owed to
// whichever process reads it.
func crashResumeOwed(g *goal) (restartClaim, bool) {
	c := g.body.CrashResume
	pending, orderedBy := crashResumeOrder(g)
	if g.body.State != seam.GoalActive || !pending {
		return restartClaim{OrderedBy: orderedBy}, false
	}
	return restartClaim{At: c.OwedAt, OperationID: c.PriorOperationID, Crash: true, OrderedBy: orderedBy}, true
}

// settleActiveGoalAtBoot handles an active goal when the previous process did
// not record a shutdown boundary. The exit marker decides whether to use the
// orderly continuation or the crash budget. An already owed crash continuation
// stays owed across another boot.
func settleActiveGoalAtBoot(g *goal, now time.Time, previous PreviousExit, log *slog.Logger) bool {
	prior, priorOp := "none", seam.OpaqueID("")
	var latest *seam.GoalContinuationDecision
	if n := len(g.body.Decisions); n > 0 {
		latest = &g.body.Decisions[n-1]
		prior, priorOp = latest.Outcome, latest.BoundaryOperationID
	}
	before := 0
	if g.body.CrashResume != nil {
		before = g.body.CrashResume.Count
	}
	receipt := func(outcome, effect string, after int) {
		_, orderedBy := crashResumeOrder(g)
		log.Info("goal crash boot decision", "module", "goals", "receipt", true, "goal_id", g.id(), "goal_revision", g.revision(), "ordered_by", orderedBy,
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
		log.Info("goal kept parked after clean exit", "module", "goals", "receipt", true, "goal_id", g.id(),
			"goal_revision", g.revision(), "prior_decision", prior, "previous_session_id", previous.SessionID,
			"previous_restart_requested", previous.RestartRequested, "crash_resume_count", before)
		return false
	case previous.Known && previous.Clean:
		recordOrderlyBootContinuation(g, latest, now)
		return true
	case before == 0:
		granted := len(g.body.Decisions)
		g.body.CrashResume = &crashResumeRecord{Count: 1, OwedAt: now, PriorDecision: prior, PriorOperationID: priorOp, DecisionsAtGrant: &granted}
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
	pending, _ := crashResumeOrder(g)
	return pending
}

// crashResumeOrder decides by append order whether a decision followed the
// grant, and names how. A grant from a build before DecisionsAtGrant predates
// every decision that carries a boot epoch (those builds stamped neither), so
// any stamped decision takes it up; only a grant with no stamped decision
// after it falls back to the wall-clock stamps those builds compared.
func crashResumeOrder(g *goal) (bool, string) {
	c := g.body.CrashResume
	if c == nil || c.OwedAt.IsZero() {
		return false, "no_crash_resume"
	}
	n := len(g.body.Decisions)
	if c.DecisionsAtGrant != nil {
		return n <= *c.DecisionsAtGrant, "decisions_at_grant"
	}
	for _, d := range g.body.Decisions {
		if d.BootEpoch != "" {
			return false, "boot_epoch_after_legacy_grant"
		}
	}
	return n == 0 || g.body.Decisions[n-1].RecordedAt.Before(c.OwedAt), "recorded_at_legacy_grant"
}
