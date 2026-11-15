package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// retainedCloseoutResults observes both job homes. A damaged child or result
// cannot be treated as proof that it does not belong to this operation.
func (s *Store) retainedCloseoutResults(ctx context.Context, st *childState, operation seam.OpaqueID) ([]seam.ChildResultObservation, error) {
	jobs, err := s.homes.Jobs.ListRetainedStrict(childJobKind)
	if err != nil {
		return nil, fmt.Errorf("read retained child assignments: %w", err)
	}
	var matches []seam.ChildResultObservation
	byID := make(map[seam.OpaqueID]seam.ChildResultObservation)
	type sourceKey struct {
		origin  seam.OpaqueID
		kind    string
		receipt seam.OpaqueID
	}
	sources := make(map[sourceKey]bool)
	for _, job := range jobs {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		var rec childOriginRecord
		if json.Unmarshal(job.Body, &rec) != nil || string(rec.Admission.WorkOriginID) != job.ID {
			return nil, fmt.Errorf("retained child assignment %s has unreadable or inconsistent identity", job.ID)
		}
		for _, obs := range rec.Results {
			if obs.SchemaVersion != seam.ChildResultSchema || obs.ResultID == "" || obs.ReceiptID == "" || obs.ResultSequence < 1 ||
				obs.ChildWorkOriginID != rec.Admission.WorkOriginID || obs.Source.OperationID == "" || obs.Source.ReceiptID == "" ||
				obs.Producer != rec.Admission.Producer || obs.Child != rec.Admission.Child || obs.Parent != rec.Admission.Destination || !validChildOutcome(obs.Outcome) {
				return nil, fmt.Errorf("retained child result in %s has incomplete or inconsistent identity", job.ID)
			}
			if err := validateChildResultSource(obs.Source); err != nil {
				return nil, fmt.Errorf("retained child result %s has invalid source: %w", obs.ResultID, err)
			}
			if _, duplicate := byID[obs.ResultID]; duplicate {
				return nil, fmt.Errorf("retained child result %s has duplicate identity", obs.ResultID)
			}
			key := sourceKey{origin: obs.ChildWorkOriginID, kind: obs.Source.Kind, receipt: obs.Source.ReceiptID}
			if sources[key] {
				return nil, fmt.Errorf("retained child result %s has a duplicate source", obs.ResultID)
			}
			sources[key] = true
			byID[obs.ResultID] = obs
			if obs.Source.OperationID == operation && obs.Outcome == seam.OutcomeCompleted {
				matches = append(matches, obs)
			}
		}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	for id, obs := range st.results {
		if obs.Source.OperationID != operation || obs.Outcome != seam.OutcomeCompleted {
			continue
		}
		saved, found := byID[id]
		if !found || saved.ChildWorkOriginID != obs.ChildWorkOriginID || saved.ReceiptID != obs.ReceiptID || saved.Source != obs.Source || saved.Producer != obs.Producer || saved.Child != obs.Child || saved.Parent != obs.Parent {
			return nil, fmt.Errorf("projected child result %s has no exact retained source", id)
		}
	}
	return matches, nil
}
