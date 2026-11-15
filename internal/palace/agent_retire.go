package palace

import (
	"context"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/standingagent"
)

// agentEntryNumbers lists the agent_def entry first, then the layer entries it names.
func agentEntryNumbers(def Memory, body seam.StandingAgentBody) []int64 {
	out := []int64{def.ID}
	for _, n := range []*int64{body.Soul, body.Role, body.AgentInstructions} {
		if n != nil {
			out = append(out, *n)
		}
	}
	return out
}

func lifecycleError(code seam.Code, cause, message string) error {
	return seam.TypedError{Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationOperatorAttention, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "palace.agents", Type: cause}}
}

func retiredName(id seam.OpaqueID, body seam.StandingAgentBody) string {
	if body.Name != nil {
		return *body.Name
	}
	return string(id)
}

// ArchiveStandingAgent validates and archives the group in one locked commit.
func (s *Store) ArchiveStandingAgent(ctx context.Context, id seam.OpaqueID) (seam.StandingAgentRetirement, error) {
	return s.transitionStandingAgent(ctx, id, true)
}

// UnarchiveStandingAgent restores the current definition and its current entries.
func (s *Store) UnarchiveStandingAgent(ctx context.Context, id seam.OpaqueID) (seam.StandingAgentRetirement, error) {
	return s.transitionStandingAgent(ctx, id, false)
}

// agentDefsByState returns the archived and the active agent_def entries,
// for one subject, or for every subject when subject is empty.
func (s *Store) agentDefsByState(ctx context.Context, subject string) (archived, active []Memory, err error) {
	view, err := s.AcquireView(ctx, AgentsDatabase)
	if err != nil {
		return nil, nil, err
	}
	defer view.Release()
	if err := view.EachMemory(ctx, func(m Memory) bool {
		if m.MemoryType == "agent_def" && (subject == "" || m.Subject == subject) {
			if m.IsArchived {
				archived = append(archived, m)
			} else {
				active = append(active, m)
			}
		}
		return true
	}); err != nil {
		return nil, nil, err
	}
	return archived, active, nil
}

// ListRetiredStandingAgents lists agents whose agent_def is archived and that
// have no active agent_def, so each can be restored.
func (s *Store) ListRetiredStandingAgents(ctx context.Context) ([]seam.RetiredStandingAgent, error) {
	archived, active, err := s.agentDefsByState(ctx, "")
	if err != nil {
		return nil, err
	}
	onRoster := map[string]bool{}
	for _, m := range active {
		onRoster[m.Subject] = true
	}
	out := []seam.RetiredStandingAgent{}
	for _, m := range archived {
		if onRoster[m.Subject] || standingagent.ValidateID(seam.OpaqueID(m.Subject)) != nil {
			continue
		}
		name := m.Subject
		if body, decodeErr := standingagent.DecodeAgentDef([]byte(m.Content)); decodeErr == nil && body.Name != nil {
			name = *body.Name
		}
		out = append(out, seam.RetiredStandingAgent{StandingAgentID: seam.OpaqueID(m.Subject), DisplayName: name, AgentDefEntry: m.ID})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AgentDefEntry < out[j].AgentDefEntry })
	return out, nil
}
