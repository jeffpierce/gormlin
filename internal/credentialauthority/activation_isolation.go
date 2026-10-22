package credentialauthority

import "context"

type ExcludedPlan struct {
	ReferenceID string
	AccountID   string
	RouteIDs    []string
	Err         error
	Stage       string
}

// PrepareActivationBatchIsolated prepares the surviving credential references
// in one batch while retaining exact causes for the failed references.
func (a *Authority) PrepareActivationBatchIsolated(ctx context.Context, batch ActivationBatch) (*PreparedActivationBatch, []ExcludedPlan, error) {
	return a.prepareActivationBatch(ctx, batch, true)
}

func excludedActivationPlan(plan ActivationPlan, err error, stage string) ExcludedPlan {
	out := ExcludedPlan{ReferenceID: plan.Target.ReferenceID, AccountID: plan.Target.AccountID, Err: err, Stage: stage}
	seen := map[string]bool{}
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			out.RouteIDs = append(out.RouteIDs, id)
		}
	}
	add(plan.Target.RouteInstanceID)
	if plan.Register != nil {
		for _, grant := range plan.Register.Grants {
			add(grant.RouteInstanceID)
		}
	}
	return out
}

func excludedAccount(plans []ExcludedPlan, account string) bool {
	for _, plan := range plans {
		if plan.AccountID == account {
			return true
		}
	}
	return false
}
