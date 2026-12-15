package tools

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// roleToolRefusal applies the admitted role's list and the live override.
// The registry still applies the tier and tool policy after this decision.
func (e ExecutionContext) roleToolRefusal(ctx context.Context, family, action string) string {
	if e.Admitted.Allows(family, action) {
		return ""
	}
	denial := e.Admitted.Denial(family, action)
	provenance, cause := "role", "outside_admitted_set"
	if e.StandingAgentAuthority != nil && e.StandingAgentID != seam.StandingAgentID && OriginFromContext(ctx).Kind != seam.FaceOriginKind {
		provenance, cause = PrimeMutationAuthority(ctx)
		if cause == "" {
			denial = ""
		} else if cause == seam.StandingAgentLacksFullAuthority {
			denial += " " + seam.StandingAgentFullAuthorityHelp
		}
	}
	// Recorded on the call's unit event (tool_unit.go); a line only when no
	// unit is in ctx.
	if unit := diag.UnitFrom(ctx); unit != nil {
		unit.Set("role", e.Admitted.Role)
		unit.Set("standing_agent_id", string(e.StandingAgentID))
		unit.Set("role_provenance", provenance)
		unit.Set("role_provenance_cause", cause)
		unit.Set("role_allowed", denial == "")
		return denial
	}
	slog.InfoContext(ctx, "standing agent role authority checked", "module", "tools",
		"decision_point", "role_admission", "role", e.Admitted.Role, "standing_agent_id", e.StandingAgentID,
		"operation_id", e.OperationID, "tool_call_id", e.ToolCallID, "subject", family+"."+action,
		"provenance", provenance, "provenance_cause", cause, "allowed", denial == "")
	return denial
}

// HasGrantedPrimaryAuthority is the grant override for a standing agent's own turn.
func HasGrantedPrimaryAuthority(ctx context.Context) bool {
	provenance, refusal := PrimeMutationAuthority(ctx)
	return refusal == "" && (provenance == seam.PrimaryAgentTurnProvenance || provenance == seam.AgentWakeProvenance)
}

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
		if !ok || writer.Kind != seam.WriterKindToolFace {
			return "tool_face", "face_role_missing"
		}
		if writer.FaceRole != string(seam.StandingAgentID) || exec.StandingAgentID != seam.StandingAgentID {
			return "tool_face", "face_role_is_not_prime"
		}
		return "tool_face", ""
	}

	prime := exec.StandingAgentID == seam.StandingAgentID
	if !prime && (exec.StandingAgentID == "" || exec.StandingAgentAuthority == nil ||
		!exec.StandingAgentAuthority.HasStandingAgentFullAuthority(exec.StandingAgentID)) {
		return "unknown", seam.StandingAgentLacksFullAuthority
	}
	if origin.Kind != seam.WriterKindLocalGUI || accepted == nil || accepted.Kind != seam.WriterKindLocalGUI || exec.IsDelegatedConversation == nil {
		return "unknown", "not_an_attached_turn"
	}

	// Idle inbox wakes use the same attachment path as interactive turns.
	// A child receiving inbox input can therefore carry no Work on this turn.
	delegated, err := exec.IsDelegatedConversation(ctx)
	if err != nil {
		cause, _ := diag.RedactOperatorSummary(err.Error())
		slog.WarnContext(ctx, "could not read the helper's operator grant", "module", "tools", "operation_id", exec.OperationID, "cause", cause,
			"effect", "the tool could not use full operator permissions")
		return "attached_turn", "conversation_grant_read_failed"
	}
	if delegated {
		return "child_conversation", "delegated_work"
	}
	if accepted.InboxOperator != nil && !*accepted.InboxOperator {
		if prime {
			return "prime_wake", ""
		}
		return seam.AgentWakeProvenance, ""
	}
	if prime {
		return "primary_prime_turn", ""
	}
	return seam.PrimaryAgentTurnProvenance, ""
}
