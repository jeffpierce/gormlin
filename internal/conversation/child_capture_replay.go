package conversation

import (
	"context"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Requalify the original source outside the global closeout mutex, then
// recheck the same saved observation before any closeout effect.
func (s *Store) replayCapturedChildResult(ctx context.Context, producer *WorkProducer, st *childState, command seam.ChildResultCaptureCommand) (seam.ChildResultObservation, bool, error) {
	childCloseoutMu.Lock()
	saved, found := st.resultForSource(command.ChildWorkOriginID, command.Source)
	childCloseoutMu.Unlock()
	if !found {
		return seam.ChildResultObservation{}, false, nil
	}
	if saved.Source != command.Source {
		return seam.ChildResultObservation{}, true, admissionConflict("child_result_source_changed", "The saved child result belongs to a different source operation.")
	}
	if err := s.verifyHistoricalAdmissionDecision(ctx, producer, saved); err != nil {
		return saved, true, err
	}
	childCloseoutMu.Lock()
	defer childCloseoutMu.Unlock()
	current, found := st.resultForSource(command.ChildWorkOriginID, command.Source)
	if !found || !reflect.DeepEqual(current, saved) {
		return saved, true, journalError(seam.CodeRouteUnavailable, "child_result_changed", "The saved child result changed during verification; retry.")
	}
	current, err := s.qualifyCapturedCloseout(ctx, st, current)
	if err == nil {
		err = s.checkCapturedResultSettlement(current)
	}
	return current, true, err
}
