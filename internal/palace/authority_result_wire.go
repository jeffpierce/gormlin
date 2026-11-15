package palace

import "github.com/jeffpierce/gormlin/internal/seam"

// authorityResultWire is the single authority-conclusion boundary. In
// particular, a lineage hop's traversal direction remains separate from the
// complete authored claim, whose canonical name is claim rather than edge.
func authorityResultWire(value ResultAuthority) seam.PalaceResultAuthority {
	out := seam.PalaceResultAuthority{Intent: string(value.Intent), Heads: authorityNodesWire(value.Heads),
		Amendments: authorityNodesWire(value.Amendments), Conflicts: authorityConflictsWire(value.Conflicts),
		Receipts: authorityReceiptsWire(value.Receipts)}
	if value.Lineage != nil {
		lineage := seam.PalaceAuthorityLineage{Origin: authorityNodeWire(value.Lineage.Origin),
			Predecessors: authorityLineageBranchesWire(value.Lineage.Predecessors),
			Successors:   authorityLineageBranchesWire(value.Lineage.Successors)}
		out.Lineage = &lineage
	}
	return out
}

func authorityLineageBranchesWire(branches []LineageBranch) []seam.PalaceAuthorityLineageBranch {
	out := make([]seam.PalaceAuthorityLineageBranch, 0, len(branches))
	for _, branch := range branches {
		hops := make([]seam.PalaceAuthorityLineageHop, 0, len(branch.Hops))
		for _, hop := range branch.Hops {
			hops = append(hops, seam.PalaceAuthorityLineageHop{From: authorityNodeWire(hop.From), To: authorityNodeWire(hop.To),
				Direction: string(hop.Direction), Claim: authorityClaimWire(hop.Edge), Receipt: authorityReceiptWire(hop.Receipt)})
		}
		out = append(out, seam.PalaceAuthorityLineageBranch{Nodes: authorityNodesWire(branch.Nodes), Hops: hops})
	}
	return out
}
