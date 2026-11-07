package palace

import (
	"context"
	"fmt"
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

// ArchiveStandingAgent archives the agent_def and the entries it names,
// agent_def first so the agent leaves the roster at once. It refuses when
// another active agent_def names one of the entries (archiving it would break
// that agent). If a later write fails, the entries already archived are put
// back and the failure is returned: nothing is left half-retired.
func (s *Store) ArchiveStandingAgent(ctx context.Context, id seam.OpaqueID) (seam.StandingAgentRetirement, error) {
	def, body, entries, err := s.planRetire(ctx, id)
	if err != nil {
		return seam.StandingAgentRetirement{}, err
	}
	done, err := s.setEntriesArchived(ctx, entries, true)
	if err != nil {
		if _, undoErr := s.setEntriesArchived(ctx, done, false); undoErr != nil {
			return seam.StandingAgentRetirement{}, fmt.Errorf("retire %s failed (%w) and the entries %v archived so far could not be put back: %v", id, err, done, undoErr)
		}
		return seam.StandingAgentRetirement{}, fmt.Errorf("retire %s failed and was rolled back: %w", id, err)
	}
	return seam.StandingAgentRetirement{StandingAgentID: id, Action: "retire", DisplayName: retiredName(id, body), AgentDefEntry: def.ID, Entries: done}, nil
}

func (s *Store) planRetire(ctx context.Context, id seam.OpaqueID) (Memory, seam.StandingAgentBody, []int64, error) {
	view, err := s.AcquireView(ctx, AgentsDatabase)
	if err != nil {
		return Memory{}, seam.StandingAgentBody{}, nil, err
	}
	defer view.Release()
	defs, err := agentDefsFor(ctx, view, string(id))
	if err != nil {
		return Memory{}, seam.StandingAgentBody{}, nil, err
	}
	if len(defs) == 0 {
		return Memory{}, seam.StandingAgentBody{}, nil, lifecycleError(seam.CodeAgentUnavailable, "agent_not_found", fmt.Sprintf("%s has no active agent_def, so there is nothing to retire.", id))
	}
	if len(defs) > 1 {
		return Memory{}, seam.StandingAgentBody{}, nil, duplicateAgentDefs(id, defs)
	}
	def := defs[0]
	body, err := standingagent.DecodeAgentDef([]byte(def.Content))
	if err != nil {
		return Memory{}, body, nil, agentEntryError("agent_def_unreadable", fmt.Sprintf("agents entry #%d (agent_def for %s) can't be read: %v", def.ID, id, err))
	}
	entries := agentEntryNumbers(def, body)
	mine := map[int64]bool{}
	for _, n := range entries[1:] {
		if _, ok := view.Memory(n); !ok {
			return def, body, nil, agentEntryError("agent_entry_missing", fmt.Sprintf("agent_def #%d for %s names entry #%d, which doesn't exist in the agents database.", def.ID, id, n))
		}
		mine[n] = true
	}
	// A scan that ends early must not read as "no other agent shares these entries": retiring then would break that agent.
	var shared error
	if err := view.EachMemory(ctx, func(other Memory) bool {
		if other.MemoryType != "agent_def" || other.IsArchived || other.ID == def.ID {
			return true
		}
		otherBody, decodeErr := standingagent.DecodeAgentDef([]byte(other.Content))
		if decodeErr != nil {
			return true
		}
		for _, n := range agentEntryNumbers(other, otherBody)[1:] {
			if mine[n] {
				shared = lifecycleError(seam.CodeAgentProtected, "entry_shared", fmt.Sprintf("%s cannot be retired: agents entry #%d is also used by %s, and archiving it would break that agent.", id, n, other.Subject))
				return false
			}
		}
		return true
	}); err != nil {
		return def, body, nil, err
	}
	return def, body, entries, shared
}

// UnarchiveStandingAgent restores a retired agent: its archived agent_def and
// the entries that agent_def names.
func (s *Store) UnarchiveStandingAgent(ctx context.Context, id seam.OpaqueID) (seam.StandingAgentRetirement, error) {
	archived, _, err := s.agentDefsByState(ctx, string(id))
	if err != nil {
		return seam.StandingAgentRetirement{}, err
	}
	active, err := s.AgentDefEntries(ctx, id)
	if err != nil {
		return seam.StandingAgentRetirement{}, err
	}
	if len(active) > 0 {
		return seam.StandingAgentRetirement{}, lifecycleError(seam.CodeAgentUnavailable, "agent_not_retired", fmt.Sprintf("%s is already on the roster (agent_def #%d); nothing to restore.", id, active[0].ID))
	}
	if len(archived) == 0 {
		return seam.StandingAgentRetirement{}, lifecycleError(seam.CodeAgentUnavailable, "agent_not_retired", fmt.Sprintf("%s has no archived agent_def, so there is nothing to restore.", id))
	}
	if len(archived) > 1 {
		return seam.StandingAgentRetirement{}, lifecycleError(seam.CodeAgentUnavailable, "retired_def_ambiguous", fmt.Sprintf("%s has %d archived agent_def entries; unarchive the right one in the Memory Bank.", id, len(archived)))
	}
	def := archived[0]
	body, err := standingagent.DecodeAgentDef([]byte(def.Content))
	if err != nil {
		return seam.StandingAgentRetirement{}, agentEntryError("agent_def_unreadable", fmt.Sprintf("agents entry #%d (agent_def for %s) can't be read: %v", def.ID, id, err))
	}
	done, err := s.setEntriesArchived(ctx, agentEntryNumbers(def, body), false)
	if err != nil {
		if _, undoErr := s.setEntriesArchived(ctx, done, true); undoErr != nil {
			return seam.StandingAgentRetirement{}, fmt.Errorf("restore %s failed (%w) and the entries %v unarchived so far could not be put back: %v", id, err, done, undoErr)
		}
		return seam.StandingAgentRetirement{}, fmt.Errorf("restore %s failed and was rolled back: %w", id, err)
	}
	return seam.StandingAgentRetirement{StandingAgentID: id, Action: "restore", DisplayName: retiredName(id, body), AgentDefEntry: def.ID, Entries: done}, nil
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

// setEntriesArchived sets the archived flag on each entry in order and returns
// the entries it changed (an entry already in that state is skipped). On
// failure it returns what it had changed so the caller can undo it.
func (s *Store) setEntriesArchived(ctx context.Context, entries []int64, archived bool) ([]int64, error) {
	var changed []int64
	for _, n := range entries {
		memory, err := s.Get(ctx, AgentsDatabase, n)
		if err != nil {
			return changed, err
		}
		if memory.IsArchived == archived {
			continue
		}
		wire := s.memoryToWire(memory)
		wire.Archived = archived
		if _, err := s.Set(ctx, AgentsDatabase, wire); err != nil {
			return changed, fmt.Errorf("agents entry #%d: %w", n, err)
		}
		changed = append(changed, n)
	}
	return changed, nil
}
