package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadGoalChildAttributionSource proves one child operation from the original
// parent acceptance, saved child admission, execution enrollment, and actual
// invocation. It returns identities only; no input or result bodies escape.
func (s *Store) ReadGoalChildAttributionSource(ctx context.Context, parentOperation, childOrigin seam.OpaqueID) (seam.GoalChildWorkSource, error) {
	var out seam.GoalChildWorkSource
	if parentOperation == "" || childOrigin == "" {
		return out, fmt.Errorf("conversation: exact parent operation and child origin required")
	}
	// A Jobs worker child is proven from its run (see proveChildProducer) whether or not
	// its parent operation is still live; only a message child needs the live parent.
	if rec, found, recErr := s.childOrigin(childOrigin); recErr == nil && found && rec.Admission.Producer.Kind == seam.DAGRunWorkProducerKind {
		return s.readGoalChildAttributionDurable(ctx, parentOperation, childOrigin)
	}
	if _, live := dispatchIntentFor(string(parentOperation)); !live {
		return s.readGoalChildAttributionDurable(ctx, parentOperation, childOrigin)
	}
	producer, identity, parentAccepted, err := s.OpenMessageWorkProducer(ctx, ctx, parentOperation)
	if err != nil {
		return out, err
	}
	if identity.ResourceID != parentOperation || parentAccepted.OperationID != parentOperation {
		return out, producerUnavailable("goal_child_parent_identity")
	}
	parentOriginEvidence, err := s.readAcceptedOrigin(ctx, parentOperation, parentAccepted)
	if err != nil {
		return out, err
	}
	parentOrigin := seam.OpaqueID("")
	if parentOriginEvidence.Kind == "work" {
		if parentOriginEvidence.Work == nil || parentOriginEvidence.Work.WorkOriginID == "" {
			return out, producerUnavailable("goal_child_parent_work_lineage")
		}
		parentOrigin = parentOriginEvidence.Work.WorkOriginID
	}
	child, err := s.ReadChildAdmission(ctx, producer, childOrigin)
	if err != nil {
		return out, err
	}
	if child.WorkOriginID != childOrigin || child.OperationID == "" || child.Producer != identity || child.Producer.ResourceID != parentOperation || !sameOptionalOrigin(child.ParentWorkOriginID, parentOrigin) {
		return out, producerUnavailable("goal_child_admission_lineage")
	}
	execution, err := s.ReadWorkExecution(ctx, producer, childOrigin)
	if err != nil {
		return out, err
	}
	if execution.Enrollment.OriginKind != "child" || execution.Enrollment.Producer != identity || execution.Enrollment.Target != child.Child || execution.Invocation == nil {
		return out, producerUnavailable("goal_child_execution_identity")
	}
	invocation := execution.Invocation
	if invocation.WorkOriginID != childOrigin || invocation.Accepted.OperationID == "" {
		return out, producerUnavailable("goal_child_invocation_identity")
	}
	childOriginEvidence, err := s.readAcceptedOrigin(ctx, invocation.Accepted.OperationID, invocation.Accepted)
	if err != nil || childOriginEvidence.Kind != "work" || childOriginEvidence.Work == nil {
		return out, producerUnavailable("goal_child_invocation_origin")
	}
	acceptedWork := childOriginEvidence.Work
	if acceptedWork.WorkOriginID != childOrigin || acceptedWork.OriginKind != "" && acceptedWork.OriginKind != "child" ||
		acceptedWork.OriginOperationID != child.OperationID || acceptedWork.Producer != identity || acceptedWork.InvocationID != invocation.InvocationID {
		return out, producerUnavailable("goal_child_invocation_lineage")
	}
	out = seam.GoalChildWorkSource{WorkOriginID: childOrigin, ParentOperationID: parentOperation,
		ParentWorkOriginID: parentOrigin, OperationID: invocation.Accepted.OperationID, PrincipalID: identity.PrincipalID,
		ProducerStandingAgentID: identity.StandingAgentID, ConversationID: child.Child.ConversationID,
		Target: execution.Enrollment.Target, OriginKind: execution.Enrollment.OriginKind}
	return out, nil
}

func (s *Store) readAcceptedOrigin(ctx context.Context, operation seam.OpaqueID, accepted seam.Accepted) (*seam.AcceptedOrigin, error) {
	dispatch, found, err := joinDispatch(ctx, operation)
	if err != nil {
		return nil, err
	}
	if !found || dispatch.Origin == nil || dispatch.Origin.ConversationID != accepted.ConversationID {
		return nil, admissionProtocol("goal_attribution_origin_association", "The retained work origin does not match its accepted operation.")
	}
	origin := *dispatch.Origin
	origin.Endpoint = dispatch.Endpoint
	return &origin, nil
}

func sameOptionalOrigin(saved *seam.OpaqueID, actual seam.OpaqueID) bool {
	if saved == nil {
		return actual == ""
	}
	return *saved != "" && *saved == actual
}
