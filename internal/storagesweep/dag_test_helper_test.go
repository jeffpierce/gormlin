package storagesweep

// dagDoc is a DAG run body as the sweep reads it: its goal, its state, and one task that holds one attempt.
// extra[0] is the attempt's child work origin, extra[1] the task's state (completed when omitted).
func dagDoc(goalID, runState string, extra ...string) map[string]any {
	origin, taskState := "", "completed"
	if len(extra) > 0 {
		origin = extra[0]
	}
	if len(extra) > 1 {
		taskState = extra[1]
	}
	return map[string]any{"state": runState, "goal_id": goalID, "tasks": []any{map[string]any{"state": taskState, "attempts": []any{map[string]any{"work_origin_id": origin}}}}}
}
