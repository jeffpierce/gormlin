package conversation

import (
	"context"
	"encoding/json"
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
	producer, identity, parentAccepted, err := s.OpenMessageWorkProducer(ctx, ctx, parentOperation)
	if err != nil {
		return out, err
	}
	if identity.ResourceID != parentOperation || parentAccepted.OperationID != parentOperation {
		return out, producerUnavailable("goal_child_parent_identity")
	}
	parentOriginEvidence, err := s.readAcceptedOrigin(ctx, parentOperation, identity.PrincipalID, parentAccepted)
	if err != nil {
		return out, err
	}
	parentOrigin := seam.OpaqueID("")
	if parentOriginEvidence.Kind == "work" {
		if parentOriginEvidence.Work == nil || parentOriginEvidence.Work.WorkOriginID == "" || parentOriginEvidence.Work.Producer.PrincipalID != identity.PrincipalID {
			return out, producerUnavailable("goal_child_parent_work_lineage")
		}
		parentOrigin = parentOriginEvidence.Work.WorkOriginID
	}
	child, err := s.ReadChildAdmission(ctx, producer, childOrigin)
	if err != nil {
		return out, err
	}
	if child.WorkOriginID != childOrigin || child.OperationID == "" || child.Producer != identity || child.Producer.ResourceID != parentOperation || child.Producer.PrincipalID != identity.PrincipalID || !sameOptionalOrigin(child.ParentWorkOriginID, parentOrigin) {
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
	childOriginEvidence, err := s.readAcceptedOrigin(ctx, invocation.Accepted.OperationID, identity.PrincipalID, invocation.Accepted)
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

func (s *Store) readAcceptedOrigin(ctx context.Context, operation, principal seam.OpaqueID, accepted seam.Accepted) (*seam.AcceptedOrigin, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	var raw string
	if err = tx.QueryRow(ctx, `SELECT origin_json FROM dispatch_intents WHERE operation_id=?`, string(operation)).Scan(&raw); err != nil {
		return nil, err
	}
	if len(raw) > maxJournalPayload {
		return nil, admissionProtocol("goal_attribution_origin_bounds", "The saved work origin exceeds its read bound.")
	}
	var saved struct {
		Origin   *seam.AcceptedOrigin `json:"origin"`
		Endpoint seam.SurfaceEndpoint `json:"endpoint"`
	}
	if json.Unmarshal([]byte(raw), &saved) != nil || saved.Origin == nil || saved.Origin.ConversationID != accepted.ConversationID ||
		saved.Endpoint.PrincipalID == "" || saved.Endpoint.PrincipalID != principal {
		return nil, admissionProtocol("goal_attribution_origin_association", "The saved work origin does not match its accepted operation.")
	}
	saved.Origin.Endpoint = saved.Endpoint
	return saved.Origin, nil
}

func sameOptionalOrigin(saved *seam.OpaqueID, actual seam.OpaqueID) bool {
	if saved == nil {
		return actual == ""
	}
	return *saved != "" && *saved == actual
}
