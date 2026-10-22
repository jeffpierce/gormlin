package palace

import (
	"context"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/standingagent"
)

// ReadStandingAgents reads one immutable Palace generation. It never elects a
// definition and never mutates a memory's access counters.
func (s *Store) ReadStandingAgents(ctx context.Context, scope seam.StandingAgentScope) ([]seam.StandingAgentDefinitionRead, error) {
	if s == nil {
		return nil, standingAgentReadFailure(seam.CodeRouteUnavailable, "agent_store_unavailable")
	}
	if scope.Database == "" || scope.Profile == "" {
		return nil, standingAgentReadFailure(seam.CodeProtocolUnqualified, "agent_scope_invalid")
	}
	view, err := s.AcquireView(ctx, scope.Database)
	if err != nil {
		return nil, err
	}
	defer view.Release()
	rows, err := readStandingAgentView(ctx, view)
	if err != nil {
		return nil, err
	}
	if s.log != nil {
		refused := 0
		for _, row := range rows {
			if row.Refusal != nil {
				refused++
				s.log.Warn("standing agent definition refused", "module", "agents", "database", scope.Database,
					"profile", scope.Profile, "standing_agent_id", row.StandingAgentID, "memory_id", row.MemoryID,
					"cause", row.Refusal.UnderlyingCause.Type)
			}
		}
		s.log.Info("standing agent definitions read", "module", "agents", "database", scope.Database,
			"profile", scope.Profile, "generation_digest", view.Generation().Digest,
			"generation_sequence", view.Generation().Sequence, "observed", len(rows), "refused", refused)
	}
	return rows, nil
}

func readStandingAgentView(ctx context.Context, view View) ([]seam.StandingAgentDefinitionRead, error) {
	generation := view.Generation()
	provenance := seam.StandingAgentReadProvenance{
		Database: generation.Database, Digest: generation.Digest, Sequence: generation.Sequence,
	}
	rows := make([]seam.StandingAgentDefinitionRead, 0)
	seen := make(map[seam.OpaqueID]int)
	err := view.EachMemory(ctx, func(memory Memory) bool {
		if memory.MemoryType != "agent_def" || memory.IsArchived {
			return true
		}
		id := seam.OpaqueID(memory.Subject)
		if prior, duplicate := seen[id]; duplicate {
			rows[prior].Body = nil
			rows[prior].Standing = false
			rows[prior].Enabled = false
			rows[prior].Refusal = standingAgentReadFailure(seam.CodeProtocolUnqualified, "agent_subject_ambiguous")
			return true
		}
		seen[id] = len(rows)
		row := seam.StandingAgentDefinitionRead{
			StandingAgentID: id, MemoryID: memory.ID, Provenance: provenance,
		}
		row.Body, row.Refusal = decodeStandingAgentMemory(memory)
		if row.Body != nil {
			row.Standing = row.Body.Standing != nil && *row.Body.Standing
			row.Enabled = row.Body.Enabled != nil && *row.Body.Enabled
		}
		rows = append(rows, row)
		return true
	})
	if err != nil {
		return nil, err
	}
	return rows, nil
}

func decodeStandingAgentMemory(memory Memory) (*seam.StandingAgentBody, *seam.TypedError) {
	if err := standingagent.ValidateID(seam.OpaqueID(memory.Subject)); err != nil {
		return nil, standingAgentReadFailure(seam.CodeProtocolUnqualified, "agent_subject_invalid")
	}
	body, err := standingagent.DecodeAgentDef([]byte(memory.Content))
	if err != nil {
		refusal := standingAgentReadFailure(seam.CodeProtocolUnqualified, "agent_body_invalid")
		refusal.Message += " Body format detail: " + safeAgentDefReason(err) + "."
		refusal.UnderlyingCause.Message = safeAgentDefReason(err)
		return nil, refusal
	}
	if body.Name == nil {
		return nil, standingAgentReadFailure(seam.CodeProtocolUnqualified, "agent_body_missing_name")
	}
	return &body, nil
}

func standingAgentReadFailure(code seam.Code, cause string) *seam.TypedError {
	message := "The agent definition is unavailable."
	phase := seam.PhaseValidation
	retry := seam.RetryNever
	if code == seam.CodeRouteUnavailable {
		phase, retry = seam.PhaseRouting, seam.RetryReconcileFirst
	} else if code == seam.CodeGenerationStale {
		retry = seam.RetryReconcileFirst
		message = "The agent definition changed. Refresh it before election."
	}
	if cause == "agent_capture_source_invalid" {
		message = "The selected Palace memory must be active, have memory_type=agent_def, and have Subject exactly equal to definition.standing_agent_id."
	} else if cause == "agent_subject_invalid" {
		message = "definition.standing_agent_id must be 1 to 128 nonwhitespace characters and match the Palace Subject exactly."
	} else if cause == "agent_subject_ambiguous" {
		message = "Only one active Palace memory_type=agent_def memory may use this exact Subject; archive or remove the duplicate before election."
	} else if cause == "agent_body_not_electable" {
		message = "The selected Palace agent_def must include name, enabled, and standing fields."
	} else if cause == "agent_body_missing_name" {
		message = "The selected Palace agent_def is missing its required name field."
	} else if strings.HasPrefix(cause, "agent_body") || strings.HasPrefix(cause, "agent_subject") {
		message = "The agent definition is invalid or ambiguous."
	}
	return &seam.TypedError{
		Code: code, Phase: phase, Retryability: retry,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationOperatorAttention, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/palace.standing_agent_reader", Type: cause},
	}
}

func safeAgentDefReason(err error) string {
	var reason string
	switch typed := err.(type) {
	case *standingagent.ProtocolError:
		reason = typed.Reason
	case *standingagent.ValidationError:
		reason = typed.Reason
	default:
		reason = "invalid field value"
	}
	var out strings.Builder
	for _, r := range reason {
		if out.Len() >= 120 {
			break
		}
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(" _-.,", r) {
			out.WriteRune(r)
		}
	}
	if out.Len() == 0 {
		return "invalid field value"
	}
	return out.String()
}

var _ seam.StandingAgentReader = (*Store)(nil)
