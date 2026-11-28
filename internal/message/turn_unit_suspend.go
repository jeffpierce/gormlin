package message

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// endSuspendedTurn ends this process's segment of a turn whose durable policy
// park was suspended, at shutdown or because another owner changed its
// lifetime. Nothing terminal is written: the operation stays resumable, and a
// restore starts a new unit on the same trace, operation and park_id. The
// event says what this segment did before it stopped, provider rounds
// included, so the two segments can be read together.
func endSuspendedTurn(job *dispatchJob, now time.Time) {
	turn := job.op.turn
	if turn == nil {
		return
	}
	cause := job.policySuspendCause
	if cause == "" {
		cause = "host_shutdown"
	}
	turn.Set("park_id", string(job.op.policyParkID))
	turn.Set("suspended", cause)
	turn.Set("terminal_written", false)
	turn.Set("inbox_settled", false)
	segment := len(job.usageAttemptIDs) - job.segmentAttemptBase
	turn.Count("usage_attempts", int64(len(job.usageAttemptIDs))) // the operation's, across restarts
	turn.Count("segment_usage_attempts", int64(segment))
	addTurnRunStages(turn, job.queuedAt, job.pickedAt, now)
	outcome := seam.UnitOutcomeHeld // resumable: a restore carries it on
	if cause == "owner_changed" {
		outcome = seam.UnitOutcomeSuperseded // another owner already moved this lifetime on
	}
	turn.SetOutcome(outcome)
	// A provider round this segment ran is an outside effect even though
	// nothing reached the transcript; say it was seen rather than claim none.
	effect := seam.EffectNone
	if segment > 0 {
		effect = seam.EffectObserved
	}
	turn.SetEffect(effect)
	turn.SetCause(seam.Cause{Source: "internal/message", Type: "policy_park_suspended", Detail: cause})
	turn.End(nil)
}
