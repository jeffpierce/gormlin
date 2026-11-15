package usage

import (
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// accountAllowances is the newest subscription allowance each subscription
// account's providers have reported, across all recorded attempts (a reading is
// the account's current state, not a window of history). A subscription account
// whose attempts carried no allowance headers is listed with none, so the
// reader says "not reported" instead of leaving the account out.
func (s *Store) accountAllowances() []seam.AccountAllowance {
	byAccount := map[seam.OpaqueID]*seam.AccountAllowance{}
	states := s.attempts.matching(func(st *attemptState) bool {
		return strings.Contains(st.view.Attribution.Metadata.IntendedClass, "subscription")
	})
	for _, st := range states {
		a := st.view.Attribution
		id := a.SelectedBinding.AccountID
		row := byAccount[id]
		if row == nil {
			// Matching rows are newest admission first. Older observations may
			// update the allowance below, but must not restore old account labels.
			row = &seam.AccountAllowance{AccountID: id, AccountLabel: a.Metadata.AccountLabel, VendorID: a.Metadata.VendorID}
			byAccount[id] = row
		}
		if o := st.view.LastObservation; o != nil && o.Allowance != nil && (row.ObservedAt == nil || o.ObservedAt.After(*row.ObservedAt)) {
			observed := o.ObservedAt
			row.ObservedAt, row.Allowance = &observed, o.Allowance
		}
	}
	out := make([]seam.AccountAllowance, 0, len(byAccount))
	for _, row := range byAccount {
		out = append(out, *row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].AccountLabel != out[j].AccountLabel {
			return out[i].AccountLabel < out[j].AccountLabel
		}
		return out[i].AccountID < out[j].AccountID
	})
	return out
}
