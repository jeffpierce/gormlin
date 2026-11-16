package usage

import "github.com/jeffpierce/gormlin/internal/seam"

// reasonInFlight is the decision reason for a request a reached ceiling
// admitted because its operation was already running.
const reasonInFlight = "in_flight_operation_continues"

// operationAdmitted is the rule for "in-flight work finishes": a ceiling stops
// new work, not work already running. Once this process admitted one provider
// request of an operation (a turn or a task), the operation's later requests
// (tool follow-ups, retries) are admitted even when a ceiling is reached, so
// nothing is left half-done. They still count toward the ceiling. An operation
// whose every request so far was held has not started and stays stopped.
func (b *book) operationAdmitted(operation seam.OpaqueID) bool {
	if operation == "" {
		return false
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, st := range b.attempts {
		if st.view.Attribution.OperationID == operation && st.view.Outcome != "held" {
			return true
		}
	}
	return false
}
