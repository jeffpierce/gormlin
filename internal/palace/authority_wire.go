package palace

// authority_wire.go — Gormlin-native; nothing ported. The earlier code had no wire
// boundary here at all: its authority values were handed straight to a tool's
// map[string]interface{} marshaller, so there is nothing to port and this file
// claims no port.
//
// It exists because internal/seam/palace_authority.go is the canonical definition
// of the per-result authority shape, and no View, ViewSet, Generation or other
// Palace in-memory structure may leave internal/palace.
// Something has to translate, once,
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
	if claim.Clamped {
		strength := claim.StoredStrength
		out.StoredStrength, out.Clamped = &strength, true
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

// authorityTimeWire renders an instant for the wire. A zero time renders empty
// rather than as year 1, so "no timestamp" stays distinguishable from a real one.
func authorityTimeWire(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(time.RFC3339Nano)
}

// maintenanceGenerationWire copies a Generation's public fields for the wire. The
// Generation value itself never crosses.
func maintenanceGenerationWire(generation Generation) seam.PalaceMaintenanceGeneration {
	return seam.PalaceMaintenanceGeneration{
		Sequence:      generation.Sequence,
		Digest:        generation.Digest,
		GraphRevision: generation.GraphRevision,
	}
}
