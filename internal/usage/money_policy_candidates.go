package usage

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const moneyPolicyCandidateLimit = 10000

func moneyEffectiveEnd(q seam.MoneyPolicyQuery, asOf time.Time) time.Time {
	if asOf.Before(q.WindowEnd) {
		return asOf.UTC()
	}
	return q.WindowEnd
}

// moneyCandidate narrows the book to attempts whose known coordinates are
// compatible with this exact lane and whose admission lies in the rule window.
// Unreported (empty) coordinates stay candidates so capture can report them.
func moneyCandidate(a seam.UsageAttribution, q seam.MoneyPolicyQuery, effectiveEnd time.Time) bool {
	s := q.Scope
	if a.AdmittedAt.Before(q.WindowStart) || !a.AdmittedAt.Before(effectiveEnd) {
		return false
	}
	known := func(have, want string) bool { return have == "" || have == want }
	b := a.SelectedBinding
	// The class is compared as a lane's (seam.SameLaneClass).
	if !known(string(b.AccountID), s.AccountID) || !known(string(b.RouteInstanceID), s.RouteInstanceID) ||
		!known(a.Metadata.BillingLaneID, s.BillingLaneID) ||
		(a.Metadata.IntendedClass != "" && !seam.SameLaneClass(s.IntendedClass, a.Metadata.IntendedClass)) {
		return false
	}
	if s.ModelBindingID != "" {
		return known(string(b.ModelBindingID), s.ModelBindingID)
	}
	model, mode := b.VendorModelID, string(b.ExecutionMode)
	if r := a.SelectedRouteModel; r != nil {
		model, mode = r.VendorModelID, string(r.ExecutionMode)
	}
	return known(model, s.VendorModelID) && known(mode, string(s.ExecutionMode))
}

func validMoneyPolicyQuery(q seam.MoneyPolicyQuery) bool {
	s := q.Scope
	legacy := s.ModelBindingID != "" && s.VendorModelID == "" && s.ExecutionMode == ""
	routeModel := s.ModelBindingID == "" && s.VendorModelID != "" && s.ExecutionMode.Valid()
	_, startOffset := q.WindowStart.Zone()
	_, endOffset := q.WindowEnd.Zone()
	return s.AccountID != "" && s.RouteInstanceID != "" && s.BillingLaneID != "" && s.IntendedClass != "" &&
		(legacy || routeModel) && q.WindowStart.UTC().Equal(q.WindowStart) && q.WindowEnd.UTC().Equal(q.WindowEnd) &&
		startOffset == 0 && endOffset == 0 && q.WindowStart.Before(q.WindowEnd) && seam.ValidMoneyCurrency(q.Currency)
}
