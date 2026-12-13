// ported from the earlier implementation
// ported 2026-09-21
// seam adaptation: none; ports verbatim, header only. Ports with the
// palace-authority-maintenance owner.
// AuthorityReceipt/newAuthorityReceipt come from authority_receipts.go and
// authorityCloneEdge from authority_common.go (both local to this owner);
// SoftRelDecision and the SoftRelOutcome* vocabulary are imported from the
// recall owner (recall_graph_soft_relevance.go) and not redeclared; the
// GraphExpansion* value types come from the crosslink owner
// (graph_expansion_types.go). Receipts are never persisted. A receipt is built
// once from the walked path and is not re-validated afterwards: not at the
// wire, not at packing.
// divergences: none.
package palace

import (
	"fmt"
)

// The old pathr names remain aliases for package-local tests and callers
// while the graph stages share the exported canonical values.
type pathrAdmissionBasis = GraphPathAdmissionBasis
type pathrAdmission = GraphPathAdmission
type pathrHop = GraphExpansionHop
type pathrReceiptInput = GraphPathReceiptInput

const (
	pathrAdmissionHardLifecycle           = GraphPathAdmissionHardLifecycle
	pathrAdmissionIndependentSoftEvidence = GraphPathAdmissionIndependentSoftEvidence
)

// GraphPathReceipt explains one admitted neighbor. It embeds the authority
// vocabulary; Hops, Nodes and Edges must describe the same ordered chain.
type GraphPathReceipt struct {
	AuthorityReceipt
	Seed      NodeRef             `json:"seed"`
	Hops      []GraphExpansionHop `json:"hops"`
	Admission GraphPathAdmission  `json:"admission"`
}

type pathrWalkedPath = GraphExpansionPath

// NewGraphPathReceipt constructs a detached, complete path receipt without
// evaluating the caller-supplied admission facts.
func NewGraphPathReceipt(input GraphPathReceiptInput) (GraphPathReceipt, error) {
	path := pathrWalkedPath{Seed: input.Seed, Path: input.Hops}
	return pathrBuildReceipt(path, input.Decision, input.Reason, input.Admission)
}

// NewGraphPathReceiptFromWalk is the direct walk-to-receipt handoff. The
// walker path remains the source of hop order and endpoint direction; this
// function only attaches the already-made admission explanation.
func NewGraphPathReceiptFromWalk(path GraphExpansionPath, decision, reason string, admission GraphPathAdmission) (GraphPathReceipt, error) {
	if path.Seed == (NodeRef{}) && len(path.Path) > 0 {
		path.Seed = path.Path[0].From
	}
	return NewGraphPathReceipt(GraphPathReceiptInput{
		Seed:      path.Seed,
		Hops:      path.Path,
		Decision:  decision,
		Reason:    reason,
		Admission: admission,
	})
}

// GraphPathAdmissionFromSoftDecision converts the soft gate's data-only
// decision into the receipt vocabulary. Rejected neighbors have no admitted
// path and therefore cannot produce a receipt.
func GraphPathAdmissionFromSoftDecision(decision SoftRelDecision) (GraphPathAdmission, error) {
	admission := GraphPathAdmission{
		Rule:     decision.Rule,
		Evidence: append([]string(nil), decision.Evidence.Sources...),
	}
	switch decision.Outcome {
	case SoftRelOutcomeAdmitted:
		admission.Basis = GraphPathAdmissionIndependentSoftEvidence
	case SoftRelOutcomeDelegated:
		admission.Basis = GraphPathAdmissionHardLifecycle
	default:
		return GraphPathAdmission{}, fmt.Errorf("graph path receipt cannot be built from soft outcome %q", decision.Outcome)
	}
	if admission.Rule == "" {
		return GraphPathAdmission{}, fmt.Errorf("graph path receipt admission rule is required")
	}
	return admission, nil
}

// NewGraphPathReceiptFromWalkDecision completes the walk -> soft gate ->
// receipt handoff without allowing a rejected neighbor onto the receipt path.
func NewGraphPathReceiptFromWalkDecision(path GraphExpansionPath, decision SoftRelDecision) (GraphPathReceipt, error) {
	admission, err := GraphPathAdmissionFromSoftDecision(decision)
	if err != nil {
		return GraphPathReceipt{}, err
	}
	return NewGraphPathReceiptFromWalk(path, string(decision.Outcome), decision.Rule, admission)
}

func pathrBuildReceipt(path pathrWalkedPath, decision, reason string, admission GraphPathAdmission) (GraphPathReceipt, error) {
	neighbor, err := pathrValidatePath(path)
	if err != nil {
		return GraphPathReceipt{}, err
	}
	if err := pathrValidateAdmission(decision, reason, admission); err != nil {
		return GraphPathReceipt{}, err
	}

	hops := make([]GraphExpansionHop, len(path.Path))
	edges := make([]ClassedSemanticEdge, len(path.Path))
	nodes := make([]NodeRef, len(path.Path))
	for i, hop := range path.Path {
		hops[i] = hop
		hops[i].Edge = authorityCloneEdge(hop.Edge)
		edges[i] = authorityCloneEdge(hop.Edge)
		nodes[i] = hop.To
	}

	subject := neighbor
	receipt := GraphPathReceipt{
		AuthorityReceipt: newAuthorityReceipt(
			AuthorityActionGraphExpansion,
			&subject,
			decision,
			reason,
			edges,
		),
		Seed:      path.Seed,
		Hops:      hops,
		Admission: cloneGraphPathAdmission(admission),
	}
	receipt.Nodes = nodes
	return receipt, nil
}

func pathrValidatePath(path pathrWalkedPath) (NodeRef, error) {
	if err := pathrValidateNode(path.Seed, "seed"); err != nil {
		return NodeRef{}, err
	}
	if len(path.Path) == 0 {
		return NodeRef{}, fmt.Errorf("graph path receipt requires a complete path, got no hops")
	}
	current := path.Seed
	for i, hop := range path.Path {
		if hop.From != current {
			return NodeRef{}, fmt.Errorf("graph path hop %d starts at %s, want %s", i, hop.From.String(), current.String())
		}
		if err := pathrValidateHop(hop, i); err != nil {
			return NodeRef{}, err
		}
		current = hop.To
	}
	return current, nil
}

func pathrValidateHop(hop GraphExpansionHop, index int) error {
	if err := pathrValidateNode(hop.From, fmt.Sprintf("hop %d from", index)); err != nil {
		return err
	}
	if err := pathrValidateNode(hop.To, fmt.Sprintf("hop %d to", index)); err != nil {
		return err
	}
	if hop.Direction != EdgeDirectionOutgoing && hop.Direction != EdgeDirectionIncoming {
		return fmt.Errorf("graph path hop %d direction must be outgoing or incoming", index)
	}
	if err := pathrValidateNode(hop.Edge.From, fmt.Sprintf("hop %d edge from", index)); err != nil {
		return err
	}
	if err := pathrValidateNode(hop.Edge.To, fmt.Sprintf("hop %d edge to", index)); err != nil {
		return err
	}
	if hop.Edge.RelationType == "" {
		return fmt.Errorf("graph path hop %d relation type is required", index)
	}
	if hop.RelationType != "" && hop.RelationType != hop.Edge.RelationType {
		return fmt.Errorf("graph path hop %d relation type %q does not match authored edge %q", index, hop.RelationType, hop.Edge.RelationType)
	}
	if !pathrValidEdgeClass(hop.Edge.Class) {
		return fmt.Errorf("graph path hop %d has invalid edge class %d", index, hop.Edge.Class)
	}
	if hop.Direction == EdgeDirectionOutgoing && (hop.Edge.From != hop.From || hop.Edge.To != hop.To) {
		return fmt.Errorf("graph path hop %d outgoing direction does not match authored edge", index)
	}
	if hop.Direction == EdgeDirectionIncoming && (hop.Edge.To != hop.From || hop.Edge.From != hop.To) {
		return fmt.Errorf("graph path hop %d incoming direction does not match authored edge", index)
	}
	return nil
}
