package conversation

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const activePolicyParkStatesSQL = "('parked','ready','resuming','cancel_requested')"

func policyParkIsActive(state string) bool {
	return state == "parked" || state == "ready" || state == "resuming" || state == "cancel_requested"
}

// EnablePolicyParks is installed by the migrated production host before any
// recovery or admission. Isolated legacy stores do not claim this new schema.
func (s *Store) EnablePolicyParks() { s.policyParksEnabled = true }

func (s *Store) retainedPolicyParkTx(ctx context.Context, q policyParkQueryer, operationID seam.OpaqueID) (bool, error) {
	if !s.policyParksEnabled {
		return false, nil
	}
	var attemptID seam.OpaqueID
	err := q.QueryRow(ctx, `SELECT attempt_id FROM conversation_policy_parks
		WHERE operation_id=? AND state IN `+activePolicyParkStatesSQL, string(operationID)).Scan(&attemptID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, interruptedRetryError{Cause: "policy_park_read_failed", Err: err}
	}
	qualified, err := qualifyPolicyParkTx(ctx, q, operationID, attemptID)
	if err != nil {
		return false, interruptedRetryError{Cause: "policy_park_qualification_failed", Err: err}
	}
	if !qualified {
		return false, interruptedRetryError{Cause: "policy_park_source_unqualified"}
	}
	s.log.Debug("conversation.dispatch.policy_park_preserved", "module", "conversation", "operation_id", operationID,
		"attempt_id", attemptID, "park_id", attemptID, "terminal_result_written", false)
	return true, nil
}
