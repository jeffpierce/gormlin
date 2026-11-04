package alerts

// holdNotice is the one mapping from a held run's cause to the words the
// operator sees: the OS toast reads it directly and the in-app notice reads it
// from the event's notice fields, so the two cannot drift apart.
func holdNotice(cause string) (title, body string) {
	switch cause {
	case "blocked_by_failed_tasks":
		return "Gormlin needs a ruling", "A run is stuck on failed tasks. Open the Board to retry or stop it."
	case "admission_held":
		return "Gormlin needs a ruling", "A run is waiting to start a task. Open the Board to see why."
	case "worker_question":
		return "Gormlin needs a ruling", "A worker is waiting for your answer. Open the Board to reply."
	}
	return "Gormlin needs a ruling", "A task is parked on a hold. Open Gormlin to review the saved evidence."
}
