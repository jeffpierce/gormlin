package goalefficiency

import "github.com/jeffpierce/gormlin/internal/seam"

// Include the work the operator explicitly superseded so its cost is not
// lost. Revocation and open rework change the comparison's eligibility.
func acceptedWork(all []seam.GoalEfficiencyAcceptanceEvent, first seam.GoalEfficiencyAcceptanceEvent) ([]seam.GoalEfficiencyAcceptanceEvent, string, string) {
	accepted := make(map[seam.OpaqueID]seam.GoalEfficiencyAcceptanceEvent)
	revoked := make(map[seam.OpaqueID]bool)
	state, reason := "complete", ""
	for _, event := range all {
		switch event.Action {
		case seam.GoalEfficiencyAccept:
			accepted[event.AcceptanceID] = event
			if event.SupersedesAcceptanceID == first.AcceptanceID {
				state, reason = "incomplete", "A newer acceptance replaces this one."
			}
		case seam.GoalEfficiencyRevoke:
			revoked[event.RelatedAcceptanceID] = true
		case seam.GoalEfficiencyRework:
			if event.RelatedAcceptanceID == first.AcceptanceID {
				state, reason = "incomplete", "Rework is still open."
			}
		}
	}
	var work []seam.GoalEfficiencyAcceptanceEvent
	for current := first; ; {
		work = append(work, current)
		delete(accepted, current.AcceptanceID)
		if revoked[current.AcceptanceID] {
			state, reason = "incomplete", "The operator revoked an acceptance."
		}
		if current.SupersedesAcceptanceID == "" {
			return work, state, reason
		}
		prior, ok := accepted[current.SupersedesAcceptanceID]
		if !ok {
			return work, "incomplete", "The total cannot include all earlier work."
		}
		current = prior
	}
}
