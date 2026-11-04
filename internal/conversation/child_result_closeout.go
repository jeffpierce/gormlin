package conversation

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A completed result whose source operation started a context rollover is a
// handoff closeout, not the work origin's result. Rollover intents that have
// not committed end with the process, so the fact is written onto the retained
// result itself (CloseoutRolloverCommandID in the child's job file), both when
// the rollover starts after the result and when the result is captured after
// the rollover started. A later result of the same origin supersedes the
// closeout by its own source, so the field never needs clearing.

// closeoutRolloverFor names the rollover started from the result's source
// operation, when the result is a completed closeout.
func closeoutRolloverFor(obs seam.ChildResultObservation) seam.OpaqueID {
	if obs.Outcome != seam.OutcomeCompleted {
		return ""
	}
	view, found := rolloverFromSource(obs.Source.OperationID)
	if !found {
		return ""
	}
	return view.CommandID
}

// markCloseoutRollover stamps the already captured completed results of the
// operation a rollover started from.
func (s *Store) markCloseoutRollover(operation, command seam.OpaqueID) {
	if operation == "" {
		return
	}
	st, err := s.children()
	if err != nil {
		s.log.Error("conversation.child.closeout_mark_failed", "module", "conversation", "operation_id", operation, "command_id", command, "cause", err.Error())
		return
	}
	var marked []seam.ChildResultObservation
	st.mu.Lock()
	for id, r := range st.results {
		if r.Source.OperationID == operation && r.Outcome == seam.OutcomeCompleted && r.CloseoutRolloverCommandID == "" {
			r.CloseoutRolloverCommandID = command
			st.results[id] = r
			marked = append(marked, r)
		}
	}
	st.mu.Unlock()
	for _, r := range marked {
		if err = s.recordChildResultDurable(r); err != nil {
			s.log.Error("conversation.child.closeout_mark_failed", "module", "conversation", "result_id", r.ResultID, "command_id", command, "cause", err.Error())
			continue
		}
		s.log.Info("conversation.child.closeout_marked", "module", "conversation", "result_id", r.ResultID, "child_origin_id", r.ChildWorkOriginID,
			"operation_id", operation, "command_id", command)
	}
}

// ChildResultCloseoutRollover reads the rollover a retained result closed out,
// from the result in the child's job file. Results written before the field
// existed carry none and read as an ordinary result.
func (s *Store) ChildResultCloseoutRollover(resultID seam.OpaqueID) (seam.OpaqueID, bool) {
	st, err := s.children()
	if err != nil {
		return "", false
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	r, ok := st.results[resultID]
	return r.CloseoutRolloverCommandID, ok && r.CloseoutRolloverCommandID != ""
}
