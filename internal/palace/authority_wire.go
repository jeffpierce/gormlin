package palace

// authority_wire.go — W-native; no quarry provenance. The quarry had no wire
// boundary here at all: its authority values were handed straight to a tool's
// map[string]interface{} marshaller, so there is nothing to port and this file
// claims no port.
//
// It exists because internal/seam/palace_authority.go is the canonical definition
// of the per-result authority shape (port manifest, section 4, last row) and
// ADR-0002 forbids a View, a ViewSet, a Generation or any Palace in-memory
// structure leaving internal/palace (ruling 8). Something has to translate, once,
// in one direction, with no decode path back: a claim value never re-enters the
// package from the wire, because a conclusion is machine-derived evidence with
// zero authority and can never become a stored claim. Keeping the translation in
// its own file is the 300-line split of the authority stage and projection rather
// than a second vocabulary — every constant it emits is
// internal/seam/palace_authority.go's.

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func authorityNodeWire(node NodeRef) seam.PalaceAuthorityNode {
	return seam.PalaceAuthorityNode{Namespace: node.Namespace, Kind: node.Kind, StableID: node.StableID}
}

func authorityNodesWire(nodes []NodeRef) []seam.PalaceAuthorityNode {
	out := make([]seam.PalaceAuthorityNode, 0, len(nodes))
	for _, node := range nodes {
		out = append(out, authorityNodeWire(node))
	}
	return out
}

// authorityClaimWire renders one authored claim with its provenance, evidence and
// validity intact. An absent ValidUntil stays absent rather than becoming the zero
// time, which is the whole reason the field is a pointer on both sides.
func authorityClaimWire(claim ClassedSemanticEdge) seam.PalaceAuthorityClaim {
	out := seam.PalaceAuthorityClaim{
		From:         authorityNodeWire(claim.From),
		To:           authorityNodeWire(claim.To),
		RelationType: claim.RelationType,
		Class:        int(claim.Class),
		Provenance: seam.PalaceAuthorityProvenance{
			Source:    string(claim.Provenance.Source),
			Actor:     claim.Provenance.Actor,
			CreatedAt: authorityTimeWire(claim.Provenance.CreatedAt),
		},
		Confidence: claim.Confidence,
		Evidence:   append([]string(nil), claim.Evidence...),
		ValidFrom:  authorityTimeWire(claim.ValidFrom),
		Retracted:  claim.Retracted,
	}
	if claim.ValidUntil != nil {
		until := authorityTimeWire(*claim.ValidUntil)
		out.ValidUntil = &until
	}
	return out
}

func authorityClaimsWire(claims []ClassedSemanticEdge) []seam.PalaceAuthorityClaim {
	out := make([]seam.PalaceAuthorityClaim, 0, len(claims))
	for _, claim := range claims {
		out = append(out, authorityClaimWire(claim))
	}
	return out
}

func authorityReceiptWire(receipt AuthorityReceipt) seam.PalaceAuthorityReceipt {
	out := seam.PalaceAuthorityReceipt{
		Action:   string(receipt.Action),
		Nodes:    authorityNodesWire(receipt.Nodes),
		Decision: receipt.Decision,
		Reason:   receipt.Reason,
		Edges:    authorityClaimsWire(receipt.Edges),
	}
	if subject, ok := receipt.SubjectNode(); ok {
		node := authorityNodeWire(subject)
		out.Subject = &node
	}
	return out
}

func authorityReceiptsWire(receipts []AuthorityReceipt) []seam.PalaceAuthorityReceipt {
	out := make([]seam.PalaceAuthorityReceipt, 0, len(receipts))
	for _, receipt := range receipts {
		out = append(out, authorityReceiptWire(receipt))
	}
	return out
}

func authorityConflictWire(bundle ContradictionBundle) seam.PalaceAuthorityConflict {
	return seam.PalaceAuthorityConflict{
		Sides:   [2]seam.PalaceAuthorityNode{authorityNodeWire(bundle.Sides[0]), authorityNodeWire(bundle.Sides[1])},
		Receipt: authorityReceiptWire(bundle.Receipt),
	}
}

func authorityConflictsWire(bundles []ContradictionBundle) []seam.PalaceAuthorityConflict {
	out := make([]seam.PalaceAuthorityConflict, 0, len(bundles))
	for _, bundle := range bundles {
		out = append(out, authorityConflictWire(bundle))
	}
	return out
}

// authorityLineageWire renders a whole walk. It is only ever called under the
// historical intent, where reaching superseded state is the point of the query.
func authorityLineageWire(walk LineageWalk) seam.PalaceAuthorityLineage {
	return seam.PalaceAuthorityLineage{
		Origin:       authorityNodeWire(walk.Origin),
		Predecessors: authorityBranchesWire(walk.Predecessors),
		Successors:   authorityBranchesWire(walk.Successors),
	}
}

func authorityBranchesWire(branches []LineageBranch) []seam.PalaceAuthorityLineageBranch {
	out := make([]seam.PalaceAuthorityLineageBranch, 0, len(branches))
	for _, branch := range branches {
		hops := make([]seam.PalaceAuthorityLineageHop, 0, len(branch.Hops))
		for _, hop := range branch.Hops {
			hops = append(hops, seam.PalaceAuthorityLineageHop{
				From:      authorityNodeWire(hop.From),
				To:        authorityNodeWire(hop.To),
				Direction: string(hop.Direction),
				Claim:     authorityClaimWire(hop.Edge),
				Receipt:   authorityReceiptWire(hop.Receipt),
			})
		}
		out = append(out, seam.PalaceAuthorityLineageBranch{Nodes: authorityNodesWire(branch.Nodes), Hops: hops})
	}
	return out
}

// ResultAuthorityWire renders one per-result conclusion for the seam's opaque
// per-item bundle and for the Admin surface. It is exported because the recall
// owner's page assembly and the maintenance audit both need exactly this, and a
// second private copy in either of them would be a second shape.
func ResultAuthorityWire(authority ResultAuthority) seam.PalaceResultAuthority {
	out := seam.PalaceResultAuthority{
		Intent:     string(authority.Intent),
		Heads:      authorityNodesWire(authority.Heads),
		Amendments: authorityNodesWire(authority.Amendments),
		Conflicts:  authorityConflictsWire(authority.Conflicts),
		Receipts:   authorityReceiptsWire(authority.Receipts),
	}
	if len(authority.Heads) == 0 {
		out.Heads = nil
	}
	if len(authority.Amendments) == 0 {
		out.Amendments = nil
	}
	if len(authority.Conflicts) == 0 {
		out.Conflicts = nil
	}
	if len(authority.Receipts) == 0 {
		out.Receipts = nil
	}
	if authority.Lineage != nil {
		lineage := authorityLineageWire(*authority.Lineage)
		out.Lineage = &lineage
	}
	return out
}

// authorityTimeWire renders an instant for the wire. A zero time renders empty
// rather than as year 1, so "no timestamp" stays distinguishable from a real one.
func authorityTimeWire(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(time.RFC3339Nano)
}

// maintenanceGenerationWire copies a Generation's public fields for the wire. The
// Generation value itself never crosses (ruling 8).
func maintenanceGenerationWire(generation Generation) seam.PalaceMaintenanceGeneration {
	return seam.PalaceMaintenanceGeneration{
		Sequence:      generation.Sequence,
		Digest:        generation.Digest,
		GraphRevision: generation.GraphRevision,
	}
}
