package goalefficiency

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// loadAcceptanceLineage follows the accepted event's supersedes links back to
// the first acceptance, within one principal's acceptance events.
func loadAcceptanceLineage(all []seam.GoalEfficiencyAcceptanceEvent, first seam.GoalEfficiencyAcceptanceEvent) ([]seam.GoalEfficiencyAcceptanceEvent, error) {
	chain := []seam.GoalEfficiencyAcceptanceEvent{first}
	seen := map[seam.OpaqueID]struct{}{first.AcceptanceID: {}}
	for current := first; current.SupersedesAcceptanceID != ""; {
		priorID := current.SupersedesAcceptanceID
		if _, exists := seen[priorID]; exists {
			return chain, fmt.Errorf("acceptance supersedes chain contains a cycle")
		}
		var prior *seam.GoalEfficiencyAcceptanceEvent
		for i := range all {
			if all[i].AcceptanceID == priorID && all[i].PrincipalID == first.PrincipalID && all[i].Action == seam.GoalEfficiencyAccept {
				prior = &all[i]
			}
		}
		if prior == nil {
			return chain, fmt.Errorf("linked acceptance is unavailable under this principal")
		}
		seen[prior.AcceptanceID] = struct{}{}
		chain = append(chain, *prior)
		current = *prior
	}
	return chain, nil
}

// acceptanceLineageStatus says whether the chain is the current, unrevoked
// accepted work.
func acceptanceLineageStatus(all []seam.GoalEfficiencyAcceptanceEvent, chain []seam.GoalEfficiencyAcceptanceEvent) (string, string) {
	for i, accepted := range chain {
		var childIDs []seam.OpaqueID
		for _, e := range all {
			if e.PrincipalID == accepted.PrincipalID && e.SupersedesAcceptanceID == accepted.AcceptanceID {
				childIDs = append(childIDs, e.AcceptanceID)
			}
		}
		if i == 0 && len(childIDs) > 0 {
			return "incomplete", "This acceptance has a recorded successor and is no longer current."
		}
		if i > 0 && (len(childIDs) != 1 || childIDs[0] != chain[i-1].AcceptanceID) {
			return "incomplete", "The accepted-work lineage has a missing or branching successor."
		}
		for _, e := range all {
			if e.PrincipalID != accepted.PrincipalID || e.GoalID != accepted.GoalID || e.RelatedAcceptanceID != accepted.AcceptanceID {
				continue
			}
			if e.Action == seam.GoalEfficiencyRevoke {
				return "incomplete", "A linked acceptance has a revocation event."
			}
			if e.Action == seam.GoalEfficiencyRework && !(i > 0 && chain[i-1].SupersedesAcceptanceID == accepted.AcceptanceID) {
				return "incomplete", "Later rework is recorded without a linked accepted successor."
			}
		}
	}
	return "complete", ""
}
