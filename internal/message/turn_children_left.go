package message

import "sort"

// causeTurnStopEndsOnlyTurn is why a stopped turn's subagents are left running.
const causeTurnStopEndsOnlyTurn = "a turn's stop ends only that turn"

// maxLoggedChildOrigins bounds the origin list on one decision line.
const maxLoggedChildOrigins = 32

// leaveTurnChildrenRunning is a turn's stop deciding about the subagents that
// turn started. A turn's stop ends the turn's own model reply and the tool
// calls it is itself running, and nothing else: each subagent keeps running,
// its result still reaches this conversation through the background work
// delivery when it finishes, and it can be stopped by itself where subagents
// are listed. Repeated stops of the same turn decide once. stopPath names the
// control that stopped the turn, for the decision line only.
func (a *Authority) leaveTurnChildrenRunning(op *opState, stopPath string) {
	if a == nil || op == nil {
		return
	}
	a.mu.Lock()
	if op.childrenLeftRunning {
		a.mu.Unlock()
		return
	}
	op.childrenLeftRunning = true
	origins := make([]string, 0, len(op.ownedChildren))
	for origin, child := range op.ownedChildren {
		if child != nil && !child.stopping {
			origins = append(origins, string(origin))
		}
	}
	left := len(origins)
	op.childStopSummary.LeftRunning = left
	a.mu.Unlock()
	if left == 0 {
		return
	}
	sort.Strings(origins)
	omitted := 0
	if len(origins) > maxLoggedChildOrigins {
		omitted = len(origins) - maxLoggedChildOrigins
		origins = origins[:maxLoggedChildOrigins]
	}
	a.logWith(op.operationID, op.traceID).Debug("message: children left running",
		"decision_point", "child_ownership", "decision", "left_running", "cause", causeTurnStopEndsOnlyTurn,
		"stop_path", stopPath, "parent_operation_id", op.operationID,
		"children_left_running", left, "child_work_origin_ids", origins,
		"child_work_origin_ids_omitted", omitted)
}
