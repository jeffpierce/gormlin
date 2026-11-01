package usage

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// timeCandidate keeps the summary focused on attempts that can match the exact
// lane. Empty (unreported) coordinates remain candidates only when every reported
// coordinate is consistent with the requested scope; capture reports them as
// gaps. Attempts that finished before the window or dispatched after it are
// not candidates.
func timeCandidate(v seam.UsageAttemptView, q seam.TimePolicyQuery, effectiveEnd time.Time) bool {
	s := q.Scope
	a := v.Attribution
	b := a.SelectedBinding
	known := func(have, want string) bool { return have == "" || have == want }
	if !known(string(b.AccountID), s.AccountID) || !known(string(b.RouteInstanceID), s.RouteInstanceID) ||
		!known(a.Metadata.BillingLaneID, s.BillingLaneID) || !known(a.Metadata.IntendedClass, s.IntendedClass) {
		return false
	}
	if s.ModelBindingID != "" {
		if !known(string(b.ModelBindingID), s.ModelBindingID) {
			return false
		}
	} else {
		model, mode := b.VendorModelID, string(b.ExecutionMode)
		if r := a.SelectedRouteModel; r != nil {
			model, mode = r.VendorModelID, string(r.ExecutionMode)
		}
		if !known(model, s.VendorModelID) || !known(mode, string(s.ExecutionMode)) {
			return false
		}
	}
	if v.FinishedAt != nil && v.FinishedAt.Before(q.WindowStart.Add(-time.Second)) {
		return false
	}
	return v.DispatchedAt == nil || !v.DispatchedAt.After(effectiveEnd)
}
