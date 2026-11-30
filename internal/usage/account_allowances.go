package usage

import (
	"sort"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// allowanceAccount is one subscription account's reading folded out of the book.
// label and vendor come from the account's newest-admitted attempt (a reading,
// not a window of history); the allowance is the newest observation any of the
// account's attempts carried, so an older admission may still update it without
// restoring an old label.
type allowanceAccount struct {
	row           *seam.AccountAllowance
	labelAt       time.Time
	labelAttempt  seam.OpaqueID
	allowanceAt   time.Time
	allowanceAtBy time.Time
	allowanceBy   seam.OpaqueID
}

// newestAdmission reports whether (at, id) is newer than the folded (at, id):
// same order as the book's newest-admission-first listing.
func newestAdmission(at time.Time, id seam.OpaqueID, thanAt time.Time, thanID seam.OpaqueID) bool {
	if thanID == "" {
		return true
	}
	if !at.Equal(thanAt) {
		return at.After(thanAt)
	}
	return id > thanID
}

// accountAllowances is the newest subscription allowance each subscription
// account's providers have reported, across all recorded attempts. A
// subscription account whose attempts carried no allowance headers is listed
// with none, so the reader says "not reported" instead of leaving the account
// out. This is a fold over the book's frozen states under its read lock, not a
// list of them: deep-cloning every matching attempt is what made
// this read cost the account's whole history (2026-11-29 cpu-high profile, 85%
// of the capture).
func (s *Store) accountAllowances() []seam.AccountAllowance {
	byAccount := map[seam.OpaqueID]*allowanceAccount{}
	s.attempts.scan(func(st *attemptState) bool {
		return strings.Contains(st.view.Attribution.Metadata.IntendedClass, "subscription")
	}, func(st *attemptState) {
		a := st.view.Attribution
		id := a.SelectedBinding.AccountID
		account := byAccount[id]
		if account == nil {
			account = &allowanceAccount{row: &seam.AccountAllowance{AccountID: id}}
			byAccount[id] = account
		}
		if newestAdmission(a.AdmittedAt, a.AttemptID, account.labelAt, account.labelAttempt) {
			account.labelAt, account.labelAttempt = a.AdmittedAt, a.AttemptID
			account.row.AccountLabel, account.row.VendorID = a.Metadata.AccountLabel, a.Metadata.VendorID
		}
		o := st.view.LastObservation
		if o == nil || o.Allowance == nil {
			return
		}
		if o.ObservedAt.After(account.allowanceAt) ||
			(o.ObservedAt.Equal(account.allowanceAt) && newestAdmission(a.AdmittedAt, a.AttemptID, account.allowanceAtBy, account.allowanceBy)) {
			observed := o.ObservedAt
			account.allowanceAt, account.allowanceAtBy, account.allowanceBy = observed, a.AdmittedAt, a.AttemptID
			// The allowance leaves the store in the reply, so copy it.
			account.row.ObservedAt, account.row.Allowance = &observed, cloneUsageData(o.Allowance)
		}
	})
	out := make([]seam.AccountAllowance, 0, len(byAccount))
	for _, account := range byAccount {
		out = append(out, *account.row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].AccountLabel != out[j].AccountLabel {
			return out[i].AccountLabel < out[j].AccountLabel
		}
		return out[i].AccountID < out[j].AccountID
	})
	return out
}
