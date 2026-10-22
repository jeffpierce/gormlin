package message

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Historical instruction bodies are resolved from the exact immutable revisions
// in the accepted native lineage, never from current Admin state or provider text.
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
		if id.StandingAgentID != job.cmd.StandingAgentID || id.Revision == 0 || id.Digest == "" || ref.ConfigRevision.IsZero() {
			return fail("native_instruction_reference_invalid")
		}
		key := fmt.Sprintf("%s/%d/%s", id.StandingAgentID, id.Revision, id.Digest)
		if seen[key] {
			continue
		}
		definition, err := a.standingAgents.ResolveStandingAgent(ctx, ref.ConfigRevision, id.StandingAgentID)
		if err != nil || definition == nil || definition.StandingAgentID != id.StandingAgentID || definition.Revision != id.Revision || definition.Digest != id.Digest {
			return fail("native_instruction_definition_mismatch")
		}
		seen[key] = true
		copyDefinition := *definition
		if failure := a.resolvePalaceInstructions(ctx, &copyDefinition); failure != nil {
			return fail("native_instruction_palace_source_unavailable")
		}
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
