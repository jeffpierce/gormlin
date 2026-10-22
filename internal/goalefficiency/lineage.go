package goalefficiency

import (
	"context"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func loadAcceptanceLineage(ctx context.Context, tx queryRows, first seam.GoalEfficiencyAcceptanceEvent) ([]seam.GoalEfficiencyAcceptanceEvent, error) {
	chain := []seam.GoalEfficiencyAcceptanceEvent{first}
	seen := map[seam.OpaqueID]struct{}{first.AcceptanceID: {}}
	for current := first; current.SupersedesAcceptanceID != ""; {
		priorID := current.SupersedesAcceptanceID
		if _, exists := seen[priorID]; exists {
			return chain, fmt.Errorf("acceptance supersedes chain contains a cycle")
		}
		var raw string
		if err := tx.QueryRow(ctx, "SELECT record_json FROM goal_efficiency_acceptances WHERE acceptance_id=? AND principal_id=? AND action='accept'", string(priorID), string(first.PrincipalID)).Scan(&raw); err != nil {
			return chain, fmt.Errorf("linked acceptance is unavailable under this principal")
		}
		var prior seam.GoalEfficiencyAcceptanceEvent
		if err := unmarshal(raw, &prior); err != nil {
			return nil, err
		}
		seen[prior.AcceptanceID] = struct{}{}
		chain = append(chain, prior)
		current = prior
	}
	return chain, nil
}

func acceptanceLineageStatus(ctx context.Context, tx queryRows, chain []seam.GoalEfficiencyAcceptanceEvent) (string, string, error) {
	for i, accepted := range chain {
		children, err := tx.Query(ctx, "SELECT acceptance_id FROM goal_efficiency_acceptances WHERE principal_id=? AND supersedes_acceptance_id=?", string(accepted.PrincipalID), string(accepted.AcceptanceID))
		if err != nil {
			return "unknown", "", err
		}
		var childIDs []string
		for children.Next() {
			var id string
			if err = children.Scan(&id); err != nil {
				children.Close()
				return "unknown", "", err
			}
			childIDs = append(childIDs, id)
		}
		if err = children.Err(); err != nil {
			children.Close()
			return "unknown", "", err
		}
		if err = children.Close(); err != nil {
			return "unknown", "", err
		}
		if i == 0 && len(childIDs) > 0 {
			return "incomplete", "This acceptance has a recorded successor and is no longer current.", nil
		}
		if i > 0 && (len(childIDs) != 1 || childIDs[0] != string(chain[i-1].AcceptanceID)) {
			return "incomplete", "The accepted-work lineage has a missing or branching successor.", nil
		}
		rows, err := tx.Query(ctx, "SELECT action FROM goal_efficiency_acceptances WHERE principal_id=? AND goal_id=? AND related_acceptance_id=?", string(accepted.PrincipalID), string(accepted.GoalID), string(accepted.AcceptanceID))
		if err != nil {
			return "unknown", "", err
		}
		for rows.Next() {
			var action string
			if err = rows.Scan(&action); err != nil {
				rows.Close()
				return "unknown", "", err
			}
			if action == string(seam.GoalEfficiencyRevoke) {
				rows.Close()
				return "incomplete", "A linked acceptance has a revocation event.", nil
			}
			if action == string(seam.GoalEfficiencyRework) {
				linkedBySuccessor := i > 0 && chain[i-1].SupersedesAcceptanceID == accepted.AcceptanceID
				if !linkedBySuccessor {
					rows.Close()
					return "incomplete", "Later rework is recorded without a linked accepted successor.", nil
				}
			}
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			return "unknown", "", err
		}
		if err = rows.Close(); err != nil {
			return "unknown", "", err
		}
	}
	return "complete", "", nil
}
