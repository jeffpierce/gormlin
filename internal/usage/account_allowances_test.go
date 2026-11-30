package usage

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func allowanceAttempt(id seam.OpaqueID, admitted time.Time, account seam.OpaqueID, label, class string,
	allowance *seam.Allowance, observed time.Time) attemptState {
	view := seam.UsageAttemptView{Attribution: seam.UsageAttribution{
		AttemptID: id, AdmittedAt: admitted,
		SelectedBinding: seam.BindingCoordinate{AccountID: account},
		Metadata:        seam.UsageBindingMetadata{AccountLabel: label, VendorID: "anthropic", IntendedClass: class},
	}}
	if allowance != nil {
		view.LastObservation = &seam.UsageObservation{Allowance: allowance, ObservedAt: observed}
	}
	return attemptState{view: view}
}

// TestAccountAllowancesFoldNewestLabelNewestObservation pins the reading: the
// label comes from the newest-admitted attempt, the allowance from the newest
// observation any attempt carried, and an account with no observed allowance is
// still listed.
func TestAccountAllowancesFoldNewestLabelNewestObservation(t *testing.T) {
	base := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	t1, t2, t3 := base, base.Add(time.Minute), base.Add(2*time.Minute)
	twoPercent := &seam.Allowance{FiveHour: &seam.AllowanceWindow{Utilization: 0.02}}
	ninePercent := &seam.Allowance{FiveHour: &seam.AllowanceWindow{Utilization: 0.09}}
	store := scaleStore(t)
	store.attempts.put(allowanceAttempt("newest-admission", t3, "acct-sub", "New Label", "subscription", nil, time.Time{}))
	store.attempts.put(allowanceAttempt("newest-observation", t1, "acct-sub", "Old Label", "subscription", ninePercent, t2))
	store.attempts.put(allowanceAttempt("older-observation", t2, "acct-sub", "Middle Label", "subscription", twoPercent, t1))
	store.attempts.put(allowanceAttempt("no-headers", t2, "acct-quiet", "Quiet", "subscription", nil, time.Time{}))
	store.attempts.put(allowanceAttempt("metered", t3, "acct-api", "API", "metered-api", ninePercent, t2))

	out := store.accountAllowances()
	if len(out) != 2 {
		t.Fatalf("allowances for %d accounts, want 2 (metered-api is not a subscription reading)", len(out))
	}
	// Sorted by account label: "New Label" before "Quiet".
	sub, quiet := out[0], out[1]
	if sub.AccountID != "acct-sub" || quiet.AccountID != "acct-quiet" {
		t.Fatalf("account order = %s, %s; want acct-sub, acct-quiet", sub.AccountID, quiet.AccountID)
	}
	if sub.AccountLabel != "New Label" {
		t.Fatalf("label = %q, want the newest-admitted attempt's label", sub.AccountLabel)
	}
	if sub.ObservedAt == nil || !sub.ObservedAt.Equal(t2) || sub.Allowance == nil ||
		sub.Allowance.FiveHour == nil || sub.Allowance.FiveHour.Utilization != 0.09 {
		t.Fatalf("allowance = %+v observed %v; want the 0.09 reading observed at %v", sub.Allowance, sub.ObservedAt, t2)
	}
	if quiet.AccountLabel != "Quiet" || quiet.ObservedAt != nil || quiet.Allowance != nil {
		t.Fatalf("quiet account = %+v; want its label and no reported allowance", quiet)
	}
}
