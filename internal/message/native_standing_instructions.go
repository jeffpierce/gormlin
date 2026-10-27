package message

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A resumed native conversation names the agents it has run as. Each is read
// from its Palace entries as they are now, like every other turn: there are
// no frozen revisions or digests (Jeff, 2026-10-27).
func (a *Authority) nativeStandingInstructions(ctx context.Context, job *dispatchJob, history seam.Transcript, decision seam.ContinuationDecision) (seam.NativeStandingInstructionState, []seam.StandingAgentDefinition, *seam.TypedError) {
	state := seam.NativeStandingInstructionState{Format: seam.NativeStandingInstructionFormat}
	fail := func(cause string) (seam.NativeStandingInstructionState, []seam.StandingAgentDefinition, *seam.TypedError) {
		return state, nil, standingAgentError(seam.CodeAgentUnavailable, cause, "The saved native conversation's standing-agent instruction history could not be qualified. No provider turn was started.")
	}
	if decision.Mode != seam.ContinuationResume {
		return state, nil, nil
	}
	if history.Continuation == nil || history.Continuation.LegacyInstructionError != "" {
		return fail("native_instruction_history_unqualified")
	}
	refs := history.Continuation.LegacyAgentDefinitions
	if len(refs) > seam.MaxLegacyAgentDefinitions {
		return fail("native_instruction_history_limit")
	}
	if len(refs) != 0 && a.standingAgents == nil {
		return fail("native_instruction_resolver_unavailable")
	}
	var definitions []seam.StandingAgentDefinition
	seen := make(map[string]bool)
	totalBytes := 0
	for _, ref := range refs {
		id := ref.Definition
		if id.StandingAgentID != job.cmd.StandingAgentID || ref.ConfigRevision.IsZero() {
			return fail("native_instruction_reference_invalid")
		}
		key := fmt.Sprintf("%s/%d", id.StandingAgentID, id.Revision)
		if seen[key] {
			continue
		}
		definition, err := a.standingAgents.ResolveStandingAgent(ctx, ref.ConfigRevision, id.StandingAgentID)
		if err != nil || definition == nil || definition.StandingAgentID != id.StandingAgentID {
			return fail("native_instruction_definition_mismatch")
		}
		seen[key] = true
		if definition.Revision != id.Revision {
			// A different agent_def entry: that history's text can't be
			// reconstructed, so it isn't quoted. The current instructions'
			// replacement header already supersedes it.
			continue
		}
		copyDefinition := *definition
		if copyDefinition.EffectiveInstructions() == "" {
			continue
		}
		totalBytes += len(copyDefinition.EffectiveInstructions())
		if totalBytes > seam.MaxLegacyAgentInstructionBytes {
			return fail("native_instruction_history_limit")
		}
		state.LegacyDefinitions = append(state.LegacyDefinitions, ref)
		definitions = append(definitions, copyDefinition)
	}
	return state, definitions, nil
}
