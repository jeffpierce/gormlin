package providerconfig

import "testing"

// This checks the independent-snapshot contract, not a claim that current
// production writers mutate a retained billing-day integer in place.
func TestDesiredDeepCopyBillingDayIsolation(t *testing.T) {
	for name, copyDesired := range map[string]func(Desired) Desired{
		"DeepCopy": Desired.DeepCopy,
		"Clone":    Desired.Clone,
	} {
		t.Run(name, func(t *testing.T) {
			day := 12
			original := Desired{Accounts: []Account{
				{ID: "one", PlanCreditBillingDay: &day},
				{ID: "two", PlanCreditBillingDay: &day},
				{ID: "unset"},
			}}
			copied := copyDesired(original)
			for i := 0; i < 2; i++ {
				got := copied.Accounts[i].PlanCreditBillingDay
				if got == nil || got == &day || *got != day {
					t.Fatalf("account %d billing day was not independently copied: %v", i, got)
				}
			}
			if copied.Accounts[2].PlanCreditBillingDay != nil {
				t.Fatal("unset billing day became set")
			}
			*copied.Accounts[0].PlanCreditBillingDay = 20
			if day != 12 || *original.Accounts[0].PlanCreditBillingDay != 12 ||
				*copied.Accounts[1].PlanCreditBillingDay != 12 {
				t.Fatal("editing one copied day changed another account or the input")
			}
			day = 5
			if *copied.Accounts[0].PlanCreditBillingDay != 20 || *copied.Accounts[1].PlanCreditBillingDay != 12 {
				t.Fatal("editing the input day changed the copied snapshot")
			}
			if got := copyDesired(Desired{}); got.Accounts != nil {
				t.Fatal("nil account list was not preserved")
			}
		})
	}
}
