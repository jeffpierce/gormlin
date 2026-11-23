package goals

import (
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// providerBackoff is the wait before the next try after the 1st, 2nd, ...
// consecutive transient provider failure; the last step repeats.
var providerBackoff = [...]time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute}

func providerBackoffFor(failures int) time.Duration {
	if failures < 1 {
		failures = 1
	}
	if failures > len(providerBackoff) {
		failures = len(providerBackoff)
	}
	return providerBackoff[failures-1]
}

// transientProviderFailure reports a failed turn the provider itself called
// retryable (seam.GoalTurnFailure.Transient) or that is a rate limit / server
// error. One the route pacer already took (Paced) is paced there, as before.
func transientProviderFailure(f *seam.GoalTurnFailure) bool {
	return f != nil && !f.Paced && (f.Transient || pacedFailure(f))
}

// providerWaitRun counts the unbroken run of provider waits at the end of the
// goal's decisions and returns when the first began. The retry continuations
// between them (reason provider_retry) belong to the run; anything else ends it.
func providerWaitRun(g *goal) (int, time.Time) {
	failures, first := 0, time.Time{}
	for i := len(g.body.Decisions) - 1; i >= 0; i-- {
		d := g.body.Decisions[i]
		switch {
		case d.Outcome == seam.GoalBoundaryAwaitProvider:
			failures, first = failures+1, d.RecordedAt
		case d.Reason == seam.GoalBoundaryReasonProviderRetry:
		default:
			return failures, first
		}
	}
	return failures, first
}

// providerWaitPlan numbers the failure being decided now and says whether the
// run has already lasted the cap, so this failure blocks instead of waiting.
func providerWaitPlan(g *goal, now time.Time) (failures int, giveUp bool, waited time.Duration) {
	prior, first := providerWaitRun(g)
	if prior > 0 {
		waited = now.Sub(first)
	}
	return prior + 1, prior > 0 && waited >= seam.GoalProviderWaitCap, waited
}

// providerRetryAt reports an active goal whose latest decision is a provider
// wait, and when its next try is due: the backoff after the later of that
// decision and its agent's last request (an operator's message starts a turn,
// which pushes the try back; that turn's own boundary then ends the wait).
func providerRetryAt(g *goal) (at time.Time, failures int, ok bool) {
	n := len(g.body.Decisions)
	if g.body.State != seam.GoalActive || n == 0 || g.body.Decisions[n-1].Outcome != seam.GoalBoundaryAwaitProvider {
		return time.Time{}, 0, false
	}
	failures, _ = providerWaitRun(g)
	return agentIdleSince(g, g.body.Decisions[n-1].RecordedAt).Add(providerBackoffFor(failures)), failures, true
}

// providerUnavailableBlocker is what the goal says after the cap: plain words,
// then the provider's last error.
func providerUnavailableBlocker(f *seam.GoalTurnFailure) *seam.GoalBlocker {
	cause := "The model provider kept failing for 2 hours; resume when it is back."
	if f != nil && f.Cause != "" {
		cause += " Last error: " + f.Cause
	}
	return &seam.GoalBlocker{Kind: seam.GoalBlockerProviderUnavailable, Cause: cause}
}

// logProviderWait writes the line for a decision about a transient provider
// failure: WARN once when the goal starts waiting and when it gives up, INFO
// for each later wait in the run. (Each retry itself is logged where the
// check-in starts it, goalruntime "goal provider retry started".)
func logProviderWait(log *slog.Logger, d seam.GoalContinuationDecision, f *seam.GoalTurnFailure, failures int, waited time.Duration) {
	if log == nil || f == nil {
		return
	}
	switch {
	case d.Outcome == seam.GoalBoundaryAwaitProvider && failures == 1:
		log.Warn("goal waiting on the model provider", "module", "goals", "goal_id", d.GoalID, "cause", f.Cause, "next_try_in", providerBackoffFor(failures).String(),
			"failure_count", failures, "gives_up_after", seam.GoalProviderWaitCap.String(), "effect", "the goal stays active; the host tries again after the wait")
	case d.Outcome == seam.GoalBoundaryAwaitProvider:
		log.Info("goal still waiting on the model provider", "module", "goals", "goal_id", d.GoalID, "cause", f.Cause, "next_try_in", providerBackoffFor(failures).String(),
			"failure_count", failures, "waited", waited.Round(time.Second).String())
	case d.Reason == seam.GoalBlockerProviderUnavailable:
		log.Warn("goal gave up waiting on the model provider", "module", "goals", "goal_id", d.GoalID, "cause", f.Cause, "failure_count", failures,
			"waited", waited.Round(time.Second).String(), "effect", "the goal is blocked until the operator resumes it")
	}
}
