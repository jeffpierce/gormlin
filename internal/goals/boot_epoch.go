package goals

import (
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A boot epoch names one process's boot (Store.epoch, a fresh id per
// process). The store stamps it on every continuation decision and
// cancellation observation it records, and "did a previous process record
// this?" is answered by comparing epochs, never a stored wall time with the
// process start: the host clock steps (NTP, sleep, WSL) and a restart takes a
// few seconds, so a previous process's record can carry a later time than
// this boot. Records from builds before boot epochs carry none; every one of
// them was written by an earlier process, so no epoch means a previous
// process. Wall-clock stamps stay for display and logs.

// unstampedRule is the rule the boot receipt states for records without an epoch.
const unstampedRule = "a record with no boot epoch was written by a previous process (a build before boot epochs, or the shutdown boundary a boot records for the previous process)"

// fromPreviousProcess reports whether a record stamped with epoch was made by
// a process other than this one.
func (s *Store) fromPreviousProcess(epoch seam.OpaqueID) bool { return epoch != s.epoch }

// unstampedTally counts what the boot settle read without an epoch, for its one receipt.
type unstampedTally struct {
	goals, decisions atomic.Int64
}

func (s *Store) tallyUnstamped(g *goal) {
	n := int64(0)
	for _, d := range g.body.Decisions {
		if d.BootEpoch == "" {
			n++
		}
	}
	if n > 0 {
		s.bootUnstamped.goals.Add(1)
		s.bootUnstamped.decisions.Add(n)
	}
}

// logUnstampedAtBoot is the boot's one receipt of the no-epoch rule.
func (s *Store) logUnstampedAtBoot(goalsRead int) {
	s.log.Info("goal records without a boot epoch treated as a previous process's", "module", "goals", "receipt", true,
		"boot_epoch", s.epoch, "goals_read", goalsRead, "goals_with_unstamped_decisions", s.bootUnstamped.goals.Load(),
		"decisions_without_epoch", s.bootUnstamped.decisions.Load(), "ordered_by", "boot_epoch", "rule", unstampedRule)
}

// logRestartClaim is the receipt of a post-restart continuation's claim on a
// goal (EvaluateGoalBoundary with HostRestart): which record it was decided
// on, the epochs or decision counts compared, and whether it was owed.
func (s *Store) logRestartClaim(g *goal, claim restartClaim, owed bool) {
	n := len(g.body.Decisions)
	attrs := []any{"goal_id", g.id(), "goal_revision", g.revision(), "boot_epoch", s.epoch, "decision_count", n,
		"crash", claim.Crash, "ordered_by", claim.OrderedBy}
	if n > 0 {
		d := g.body.Decisions[n-1]
		attrs = append(attrs, "latest_decision_id", d.DecisionID, "latest_decision_outcome", d.Outcome,
			"latest_decision_boot_epoch", d.BootEpoch, "latest_from_previous_process", s.fromPreviousProcess(d.BootEpoch))
	}
	if c := g.body.CrashResume; c != nil {
		grant := -1
		if c.DecisionsAtGrant != nil {
			grant = *c.DecisionsAtGrant
		}
		attrs = append(attrs, "crash_resume_count", c.Count, "crash_decisions_at_grant", grant)
	}
	outcome, effect := "claimed", "the one continuation owed after the restart runs now"
	if !owed {
		outcome, effect = "not_owed", "no continuation: a decision after the restart already took it, or none was owed"
	}
	s.logEvent("goal restart claim decided", append(attrs, "outcome", outcome, "effect", effect)...)
}
