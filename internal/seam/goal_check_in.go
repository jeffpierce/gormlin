package seam

import "time"

// GoalCheckInInterval is how long the agent of an active goal may sit idle on
// work that has not reported before the host starts a check-in turn for it. A
// goal that waits on its jobs, runs or helper agents is continued the moment
// one of them ends; the check-in is what continues it when none of them ever
// does (a task that never started, a worker that hangs, a held run).
const GoalCheckInInterval = 10 * time.Minute

// GoalBoundaryReasonCheckIn is the reason on a continuation the host started
// on the check-in timer instead of at a turn's end or a child's end.
const GoalBoundaryReasonCheckIn = "check_in"
