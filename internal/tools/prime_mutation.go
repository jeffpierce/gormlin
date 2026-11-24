package tools

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PrimeMutationAuthority checks host provenance for role-protected tool writes.
// Both return values are bounded audit labels. An empty refusal means allowed.
func PrimeMutationAuthority(ctx context.Context) (provenance, refusal string) {
	exec := ExecutionContextFrom(ctx)
	accepted := exec.AcceptedOrigin
	if accepted != nil && accepted.Work != nil {
		switch {
		case accepted.Work.Producer.Kind == seam.DAGRunWorkProducerKind:
			return "dag_worker", "delegated_work"
		case accepted.Work.OriginKind == "child":
			return "spawned_child", "delegated_work"
		default:
			return "work", "unsupported_work_origin"
		}
	}
	if exec.GoalExecution != nil && exec.GoalExecution.WorkRole == "delegated" {
		return "delegated_goal", "delegated_work"
	}

	origin := OriginFromContext(ctx)
	if origin.Kind == seam.FaceOriginKind {
		// The face transport admits only configured families before dispatch
		// and stamps the configured role. Its Ask-card coordinate alone
		// grants no authority.
		writer, ok := seam.WriterFrom(ctx)
		if !ok || writer.Kind != seam.WriterKindToolFace || exec.OperationID == "" ||
			writer.OperationID != string(exec.OperationID) {
			return "tool_face", "face_provenance_missing"
		}
		if writer.FaceRole != string(seam.StandingAgentID) || exec.StandingAgentID != seam.StandingAgentID {
			return "tool_face", "face_role_is_not_prime"
		}
		return "tool_face", ""
	}

	if exec.StandingAgentID != seam.StandingAgentID {
		return "unknown", "standing_agent_is_not_prime"
	}
	if origin.Kind != seam.WriterKindLocalGUI || accepted == nil || accepted.Kind != seam.WriterKindLocalGUI ||
		accepted.AttachmentID == "" || accepted.ConversationID == "" || exec.OperationID == "" || exec.IsDelegatedConversation == nil {
		return "unknown", "accepted_turn_provenance_missing"
	}

	// Idle inbox wakes use the same attachment path as interactive turns.
	// A child receiving inbox input can therefore carry no Work on this turn.
	delegated, err := exec.IsDelegatedConversation(ctx)
	if err != nil {
		return "attached_turn", "conversation_provenance_unavailable"
	}
	if delegated {
		return "child_conversation", "delegated_work"
	}
	if accepted.InboxOperator != nil && !*accepted.InboxOperator {
		return "prime_wake", ""
	}
	return "primary_prime_turn", ""
}
