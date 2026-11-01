package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PendingCancels lists cancellations whose outcome has not been recorded.
func (s *Store) PendingCancels(_ context.Context, runID seam.OpaqueID) ([]CancelWork, error) {
	out := []CancelWork{}
	err := s.read(runID, func(r *runDoc) error {
		for _, c := range r.Cancels {
			if c.Response == "" {
				out = append(out, CancelWork{CommandID: c.CommandID, RunID: runID, TaskID: c.TaskID, AttemptID: c.AttemptID, WorkOriginID: c.WorkOriginID})
			}
		}
		return nil
	})
	return out, err
}

func (s *Store) RecordCancelResponse(_ context.Context, runID, attemptID, commandID seam.OpaqueID, response string) error {
	switch response {
	case "stopped_before_admission", string(seam.CancelledBeforeStart), string(seam.CompletedBeforeCancel), string(seam.CancelEffectUnobserved), string(seam.CancelNotFound):
	default:
		return invalid("cancel_response", "Cancellation response is not a qualified request outcome")
	}
	return s.mutate(runID, func(r *runDoc) error {
		var c *cancelDoc
		for _, x := range r.Cancels {
			if x.CommandID == commandID && x.AttemptID == attemptID {
				c = x
			}
		}
		if c == nil {
			return invalid("cancel_missing", "The cancellation request does not exist.")
		}
		if c.Response == response {
			return errNoChange
		}
		if c.Response != "" {
			return conflict("cancel_response_changed", "The cancellation request already has a recorded response")
		}
		c.Response = response
		if _, a := r.attempt(attemptID); a != nil {
			a.CancelResponse = response
		}
		r.touch()
		r.appendLog("cancel_response", "", string(attemptID), response, "")
		s.log.Info("DAG cancel response recorded", "module", "dag", "run_id", runID, "attempt_id", attemptID, "response", response)
		return nil
	})
}
