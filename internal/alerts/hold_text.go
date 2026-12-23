package alerts

import "github.com/jeffpierce/gormlin/internal/seam"

// noticeText is the one mapping from an event that waits on the operator to
// the words the operator sees: the OS toast reads it directly and the in-app
// notice reads it from the event's notice fields, so the two cannot drift
// apart. Other kinds have no host-worded notice.
func noticeText(event seam.AlertEvent) (title, body string) {
	switch event.EventKind {
	case seam.AlertTaskHolding:
		return holdNotice(event.Reason)
	case seam.AlertGoalBlocked:
		return goalBlockedNotice(event.Reason)
	case seam.AlertScheduleRun:
		return "A scheduled run did not finish", event.Title + ". " + event.Reason
	}
	return "", ""
}

// holdNotice words a held run by its cause.
func holdNotice(cause string) (title, body string) {
	switch cause {
	case "blocked_by_failed_tasks":
		return "Gormlin needs a ruling", "A run is stuck on failed tasks. Open the Board to retry or stop it."
	case "interrupted_tasks":
		return "Gormlin needs a ruling", "A run's work stopped before it finished. Open the Board to retry or stop it."
	case "dispatch_stalled":
		return "A task has not started", "A task was admitted but its worker has not started yet. It may still start by itself; open the Board to retry or cancel it."
	case "admission_held":
		return "Gormlin needs a ruling", "A run is waiting to start a task. Open the Board to see why."
	case "worker_question":
		return "Gormlin needs a ruling", "A worker is waiting for your answer. Open the Board to reply."
	}
	return "Gormlin needs a ruling", "A task is parked on a hold. Open Gormlin to review the saved evidence."
}

// goalBlockedNotice words a blocked goal: its text is the blocker's cause.
func goalBlockedNotice(cause string) (title, body string) {
	if cause == "" {
		cause = "A goal stopped continuing; it waits for you to resume or stop it."
	}
	return "A goal is blocked", cause
}
