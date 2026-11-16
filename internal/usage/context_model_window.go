package usage

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RetainedOperationModelWindow returns an earlier admission's structured window,
// never counters from that admission. The caller retains the latest input usage
// and qualifies the returned window's observation provenance independently.
func (s *Store) RetainedOperationModelWindow(ctx context.Context, latest seam.UsageAttribution) (*seam.UsageAttemptView, error) {
	if latest.OperationID == "" || latest.ConversationID == "" || latest.AttemptID == "" ||
		latest.SelectedRouteModel == nil || latest.AdmittedAt.IsZero() {
		return nil, errors.New("operation window scope is incomplete")
	}
	cutoff := latest.AdmittedAt
	states := s.attempts.matching(func(st *attemptState) bool {
		a := st.view.Attribution
		return a.OperationID == latest.OperationID && a.ConversationID == latest.ConversationID &&
			!a.AdmittedAt.After(cutoff) && a.AttemptID != latest.AttemptID &&
			seam.MeasuresConversationContext(a.Purpose) && a.ModelWindow != nil && a.ModelWindow.InputTokenLimit > 0
	})
	for _, st := range states {
		view := st.view
		a := view.Attribution
		if a.SelectedRouteModel != nil && a.ModelWindow != nil &&
			seam.SameRouteModelSelection(a.SelectedRouteModel.RouteModelIntent, latest.SelectedRouteModel.RouteModelIntent) {
			return &view, nil
		}
	}
	return nil, nil
}
