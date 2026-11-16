package dag

// cancelHeldTask settles a cancel of one task whose attempt is held with
// nothing running: the task is cancelled now and no cancel is sent, because
// there is no work for one to reach. It reports false for a live attempt,
// which takes the ordinary cancel request instead.
func cancelHeldTask(r *runDoc, t *taskDoc, a *attemptDoc) (bool, error) {
	if !heldWithoutWork(r, a) {
		return false, nil
	}
	if t.State == "completed" || t.State == "failed" || t.State == "cancelled" {
		return true, held("cancel_terminal", "The selected DAG task already has a terminal outcome.")
	}
	t.State, t.Reason, t.Pending = "cancelled", reasonCancelledWhileHeld, nil
	r.appendLog("task_cancelled", string(t.ID), string(a.ID), reasonCancelledWhileHeld, "")
	refreshRunState(r)
	r.touch()
	return true, nil
}
