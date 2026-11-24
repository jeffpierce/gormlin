package palace

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/standingagent"
)

// AgentsDatabase holds every standing agent (project lead, 2026-10-27: "It takes a
// soul entry, a role entry, and agent_instructions entry, no hashes, no
// nothing"). An agent is its agent_def entry (Subject = the agent id) plus
// the soul, role and agent_instructions entries that agent_def names by entry
// number. They are read as they are right now; nothing is hashed, captured
// or elected.
const AgentsDatabase = "agents"

// ReadStandingAgent returns the agent, or nil when it has no agent_def.
func (s *Store) ReadStandingAgent(ctx context.Context, id seam.OpaqueID) (*seam.StandingAgentDefinition, error) {
	if s == nil {
		return nil, agentEntryError("palace_unavailable", "The Palace is unavailable, so this agent's soul, role and instructions can't be read.")
	}
	view, err := s.AcquireView(ctx, AgentsDatabase)
	if err != nil {
		return nil, err
	}
	defer view.Release()
	defs, err := agentDefsFor(ctx, view, string(id))
	if err != nil {
		return nil, err
	}
	switch len(defs) {
	case 0:
		return nil, nil
	case 1:
		return agentFromEntries(view, defs[0])
	default:
		return nil, duplicateAgentDefs(id, defs)
	}
}

// ListStandingAgents returns every agent with an agent_def. An agent whose
// entries can't be read is reported as a refusal; the others still list.
func (s *Store) ListStandingAgents(ctx context.Context) ([]seam.StandingAgentDefinition, []seam.StandingAgentRefusal, error) {
	if s == nil {
		return nil, nil, agentEntryError("palace_unavailable", "The Palace is unavailable, so standing agents can't be read.")
	}
	view, err := s.AcquireView(ctx, AgentsDatabase)
	if err != nil {
		return nil, nil, err
	}
	defer view.Release()
	bySubject := map[string][]Memory{}
	if err := view.EachMemory(ctx, func(memory Memory) bool {
		if memory.MemoryType == "agent_def" && !memory.IsArchived {
			bySubject[memory.Subject] = append(bySubject[memory.Subject], memory)
		}
		return true
	}); err != nil {
		return nil, nil, err
	}
	ids := make([]string, 0, len(bySubject))
	for id := range bySubject {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	agents := make([]seam.StandingAgentDefinition, 0, len(ids))
	var refusals []seam.StandingAgentRefusal
	for _, id := range ids {
		defs := bySubject[id]
		var agent *seam.StandingAgentDefinition
		var readErr error
		if len(defs) == 1 {
			agent, readErr = agentFromEntries(view, defs[0])
		} else {
			readErr = duplicateAgentDefs(seam.OpaqueID(id), defs)
		}
		if readErr != nil {
			refusal := seam.StandingAgentRefusal{StandingAgentID: seam.OpaqueID(id), Revision: uint64(defs[0].ID),
				Code: seam.CodeAgentUnavailable, Cause: readErr.Error()}
			if len(defs) == 1 {
				refusal.AgentDefEntry = defs[0].ID
			}
			refusals = append(refusals, refusal)
			continue
		}
		agents = append(agents, *agent)
	}
	return agents, refusals, nil
}

// agentDefsFor lists id's active agent_defs. A scan that ends early (a released view, a cancelled context) is an
// error, never a short list: a short list reads as "this agent has no definition".
func agentDefsFor(ctx context.Context, view View, id string) ([]Memory, error) {
	var defs []Memory
	err := view.EachMemory(ctx, func(memory Memory) bool {
		if memory.MemoryType == "agent_def" && !memory.IsArchived && memory.Subject == id {
			defs = append(defs, memory)
		}
		return true
	})
	return defs, err
}

func agentFromEntries(view View, def Memory) (*seam.StandingAgentDefinition, error) {
	id := seam.OpaqueID(def.Subject)
	if err := standingagent.ValidateID(id); err != nil {
		return nil, agentEntryError("agent_id_invalid", fmt.Sprintf("agents entry #%d is an agent_def whose subject is not a valid agent id.", def.ID))
	}
	body, err := standingagent.DecodeAgentDef([]byte(def.Content))
	if err != nil {
		return nil, agentEntryError("agent_def_unreadable", fmt.Sprintf("agents entry #%d (agent_def for %s) can't be read: %v", def.ID, id, err))
	}
	agent := &seam.StandingAgentDefinition{StandingAgentID: id, Revision: uint64(def.ID), AgentDefEntry: def.ID,
		DisplayName: string(id), Enabled: true, Model: body.Model, Database: body.Database, Fallbacks: body.Fallbacks,
		MaxTokens: body.MaxTokens, ContextWindow: body.ContextWindow, Temperature: body.Temperature, Thinking: body.Thinking,
		ThinkingLevel: body.ThinkingLevel, Effort: body.Effort}
	if body.Name != nil {
		agent.DisplayName = *body.Name
	}
	if body.Enabled != nil {
		agent.Enabled = *body.Enabled
	}
	if body.Standing != nil {
		agent.Standing = *body.Standing
	}
	var parts []string
	for _, layer := range []struct {
		label, key string
		entry      *int64
		into       *int64
	}{{"Soul", "soul", body.Soul, &agent.SoulEntry}, {"Role", "role", body.Role, &agent.RoleEntry},
		{"Agent instructions", "agent_instructions", body.AgentInstructions, &agent.InstructionsEntry}} {
		if layer.entry == nil {
			continue
		}
		entry, ok := view.Memory(*layer.entry)
		if !ok {
			return nil, agentEntryError("agent_entry_missing", fmt.Sprintf("agent_def #%d for %s names %s entry #%d, which doesn't exist in the agents database.", def.ID, id, layer.key, *layer.entry))
		}
		if entry.IsArchived {
			return nil, agentEntryError("agent_entry_archived", fmt.Sprintf("agent_def #%d for %s names %s entry #%d, which is archived.", def.ID, id, layer.key, *layer.entry))
		}
		*layer.into = entry.ID
		text := entry.Content
		if layer.key == "role" {
			list, prose, err := standingagent.ParseRoleTools(entry.Content)
			if err != nil {
				return nil, agentEntryError("role_tools_unreadable", fmt.Sprintf("agents entry #%d (role for %s) has a tool list that can't be read: %v", entry.ID, id, err))
			}
			agent.Tools, text = toolsPtr(list), prose
		}
		parts = append(parts, layer.label+":\n"+text)
	}
	agent.Instructions = strings.Join(parts, "\n\n")
	return agent, nil
}

func duplicateAgentDefs(id seam.OpaqueID, defs []Memory) error {
	numbers := make([]string, 0, len(defs))
	evidence := &seam.StandingAgentDuplicateEvidence{Total: len(defs)}
	for i, def := range defs {
		numbers = append(numbers, fmt.Sprintf("#%d", def.ID))
		if i < len(evidence.EntryIDs) {
			evidence.EntryIDs[i] = def.ID
			evidence.Count++
		}
	}
	err := agentEntryError("agent_def_duplicate", fmt.Sprintf("%s has %d active agent_def entries (%s); archive all but one.", id, len(defs), strings.Join(numbers, ", "))).(seam.TypedError)
	err.StandingAgentDuplicate = evidence
	return err
}

func agentEntryError(cause, message string) error {
	return seam.TypedError{Code: seam.CodeAgentUnavailable, Phase: seam.PhaseValidation, Retryability: seam.RetryAfterUserAction,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationOperatorAttention,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "palace.agents", Type: cause}}
}

var _ seam.StandingAgentEntries = (*Store)(nil)

// AgentDefEntries returns the active agent_def entries for one agent, in any
// format. Boot uses it to move election-era agents into their three entries.
func (s *Store) AgentDefEntries(ctx context.Context, id seam.OpaqueID) ([]Memory, error) {
	if s == nil {
		return nil, agentEntryError("palace_unavailable", "The Palace is unavailable.")
	}
	view, err := s.AcquireView(ctx, AgentsDatabase)
	if err != nil {
		return nil, err
	}
	defer view.Release()
	return agentDefsFor(ctx, view, string(id))
}

// AllAgentDefEntries returns every active agent_def entry, for every agent, in
// any format. Boot converts each old-shape one (cmd/gormlin
// standing_agent_old_shape.go); converting only the default agent's left
// the project lead's "prime" refused on every boot from 2026-10-27 to 2026-11-06.
func (s *Store) AllAgentDefEntries(ctx context.Context) ([]Memory, error) {
	if s == nil {
		return nil, agentEntryError("palace_unavailable", "The Palace is unavailable.")
	}
	view, err := s.AcquireView(ctx, AgentsDatabase)
	if err != nil {
		return nil, err
	}
	defer view.Release()
	var defs []Memory
	if err := view.EachMemory(ctx, func(memory Memory) bool {
		if memory.MemoryType == "agent_def" && !memory.IsArchived {
			defs = append(defs, memory)
		}
		return true
	}); err != nil {
		return nil, err
	}
	return defs, nil
}

func toolsPtr(list []string) *[]string {
	if list == nil {
		return nil
	}
	return &list
}
