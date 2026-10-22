// ported from gormlin-app internal/palace/graph_path_receipt_support.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none; ports verbatim, header only. Travels with
// graph_path_receipts.go under ruling R45; the edge-class check uses the
// open-enum name method (graph_edge_class_names.go) rather than a second
// EdgeClass table.
// divergences: none.
package palace

import (
	"fmt"
	"strings"
)

func pathrValidateAdmission(decision, reason string, admission pathrAdmission) error {
	if strings.TrimSpace(decision) == "" {
		return fmt.Errorf("graph path receipt decision is required")
	}
	if strings.TrimSpace(reason) == "" {
		return fmt.Errorf("graph path receipt admission reason is required")
	}
	switch admission.Basis {
	case pathrAdmissionHardLifecycle, pathrAdmissionIndependentSoftEvidence:
	default:
		return fmt.Errorf("graph path receipt admission basis %q is invalid", admission.Basis)
	}
	if strings.TrimSpace(admission.Rule) == "" {
		return fmt.Errorf("graph path receipt admission rule is required")
	}
	for i, evidence := range admission.Evidence {
		if strings.TrimSpace(evidence) == "" {
			return fmt.Errorf("graph path receipt admission evidence %d is empty", i)
		}
	}
	if admission.Basis == pathrAdmissionIndependentSoftEvidence && len(admission.Evidence) == 0 {
		return fmt.Errorf("graph path receipt independent soft evidence is required")
	}
	return nil
}

func pathrValidateNode(ref NodeRef, name string) error {
	if _, err := NewNodeRef(ref.Namespace, ref.Kind, ref.StableID); err != nil {
		return fmt.Errorf("graph path receipt %s: %w", name, err)
	}
	return nil
}

func pathrValidEdgeClass(class EdgeClass) bool {
	return class.String() != ""
}

func cloneGraphPathAdmission(admission GraphPathAdmission) GraphPathAdmission {
	admission.Evidence = append([]string(nil), admission.Evidence...)
	return admission
}

func cloneGraphPathReceipt(receipt GraphPathReceipt) GraphPathReceipt {
	clone := receipt
	if receipt.Subject != nil {
		subject := *receipt.Subject
		clone.Subject = &subject
	}
	clone.Nodes = append([]NodeRef(nil), receipt.Nodes...)
	clone.Edges = authorityCloneEdges(receipt.Edges)
	clone.Hops = make([]GraphExpansionHop, len(receipt.Hops))
	for i, hop := range receipt.Hops {
		clone.Hops[i] = hop
		clone.Hops[i].Edge = authorityCloneEdge(hop.Edge)
	}
	clone.Admission = cloneGraphPathAdmission(receipt.Admission)
	return clone
}
