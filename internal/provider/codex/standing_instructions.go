package codex

import (
	"encoding/json"
	"errors"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// composeStandingAgentInstructions makes the provider-side overlay explicit.
// The current definition bytes remain intact inside the wrapper; an empty
// definition is still a nonempty revocation instruction so persisted native
// context cannot treat an empty update as permission to retain old rules.
func composeStandingAgentInstructions(instructions string) string {
	return provider.ComposeStandingAgentInstructions(instructions)
}

const nativeComputerUseDiscoveryInstruction = "When the registered Gormlin computer_use tool is needed, Codex Code Mode JavaScript may inspect ALL_TOOLS and call computer_use through its registered Gormlin host namespace. This wrapper is discovery and orchestration only; it is not host exec or an OS shell. Use computer_use as the only source of desktop effects. Do not substitute shell commands, host exec, or another effect tool for desktop actions. Other user restrictions on tools and effects remain binding."

func composeNativeHostToolInstructions(instructions string, control *seam.HostToolControl) string {
	if control == nil {
		return instructions
	}
	for _, definition := range control.Definitions {
		if definition.Name == "computer_use" {
			return instructions + "\n\n" + nativeComputerUseDiscoveryInstruction
		}
	}
	return instructions
}

type legacyInstructionJSON struct {
	Type                  string                 `json:"type"`
	Format                string                 `json:"format"`
	Scope                 string                 `json:"scope"`
	Status                string                 `json:"status"`
	UnrelatedInstructions string                 `json:"unrelated_instructions"`
	LegacyDefinitions     []legacyDefinitionJSON `json:"legacy_definitions"`
}

type legacyDefinitionJSON struct {
	StandingAgentID string          `json:"standing_agent_id"`
	Revision        uint64          `json:"revision"`
	Digest          string          `json:"digest"`
	ConfigRevision  json.RawMessage `json:"config_revision"`
	Instructions    string          `json:"instructions"`
}

// composeNativeStandingInstructions adds exact, authority-validated legacy
// bodies only when resuming. The metadata section is attribution, not a
// general instruction reset: unrelated provider/system/developer/user content
// remains in force. Bodies are never logged or placed in receipts.
func composeNativeStandingInstructions(definition string, decision string, state seam.NativeStandingInstructionState, legacy []seam.StandingAgentDefinition) (string, seam.NativeStandingInstructionState, error) {
	stateCopy := cloneNativeStandingState(state)
	if stateCopy.Format == "" {
		stateCopy.Format = seam.NativeStandingInstructionFormat
	}
	if stateCopy.Format != seam.NativeStandingInstructionFormat {
		return "", seam.NativeStandingInstructionState{}, errors.New("codex: native standing instruction format is unknown")
	}
	if decision != seam.ContinuationResume {
		if len(stateCopy.LegacyDefinitions) != 0 || len(legacy) != 0 {
			return "", seam.NativeStandingInstructionState{}, errors.New("codex: legacy instruction attribution requires resume")
		}
		stateCopy.LegacyDefinitions = nil
		return composeStandingAgentInstructions(definition), stateCopy, nil
	}
	if len(legacy) == 0 {
		if len(stateCopy.LegacyDefinitions) != 0 {
			return "", seam.NativeStandingInstructionState{}, errors.New("codex: legacy instruction attribution body missing")
		}
		return composeStandingAgentInstructions(definition), stateCopy, nil
	}
	if len(legacy) > seam.MaxLegacyAgentDefinitions || len(stateCopy.LegacyDefinitions) > seam.MaxLegacyAgentDefinitions {
		return "", seam.NativeStandingInstructionState{}, errors.New("codex: legacy instruction attribution exceeds definition bound")
	}
	refs := make(map[string]seam.NativeAgentDefinitionRef, len(stateCopy.LegacyDefinitions))
	for _, ref := range stateCopy.LegacyDefinitions {
		key := legacyDefinitionKey(ref.Definition)
		if ref.Definition.StandingAgentID == "" || ref.Definition.Revision == 0 || ref.Definition.Digest == "" || ref.ConfigRevision.IsZero() || refs[key].Definition.StandingAgentID != "" {
			return "", seam.NativeStandingInstructionState{}, errors.New("codex: legacy instruction attribution identity is invalid")
		}
		refs[key] = ref
	}
	bodies := make(map[string]seam.StandingAgentDefinition, len(legacy))
	for _, definition := range legacy {
		key := acceptedDefinitionKey(definition)
		if definition.StandingAgentID == "" || definition.Revision == 0 || definition.Digest == "" || bodies[key].StandingAgentID != "" {
			return "", seam.NativeStandingInstructionState{}, errors.New("codex: legacy instruction attribution body identity is invalid")
		}
		if _, ok := refs[key]; !ok || refs[key].ConfigRevision.IsZero() {
			return "", seam.NativeStandingInstructionState{}, errors.New("codex: legacy instruction attribution metadata mismatch")
		}
		bodies[key] = definition
	}
	for key := range refs {
		if _, ok := bodies[key]; !ok {
			return "", seam.NativeStandingInstructionState{}, errors.New("codex: legacy instruction attribution body missing")
		}
	}
	items := make([]legacyDefinitionJSON, 0, len(legacy))
	filtered := make([]seam.NativeAgentDefinitionRef, 0, len(legacy))
	bytes := 0
	for _, definition := range legacy {
		if definition.EffectiveInstructions() == "" {
			continue
		}
		key := acceptedDefinitionKey(definition)
		ref, ok := refs[key]
		if !ok || ref.Definition.StandingAgentID != definition.StandingAgentID || ref.Definition.Revision != definition.Revision || ref.Definition.Digest != definition.Digest {
			return "", seam.NativeStandingInstructionState{}, errors.New("codex: legacy instruction attribution metadata mismatch")
		}
		if bytes+len([]byte(definition.EffectiveInstructions())) > seam.MaxLegacyAgentInstructionBytes {
			return "", seam.NativeStandingInstructionState{}, errors.New("codex: legacy instruction attribution exceeds byte bound")
		}
		bytes += len([]byte(definition.EffectiveInstructions()))
		configRevision, _ := ref.ConfigRevision.MarshalJSON()
		items = append(items, legacyDefinitionJSON{StandingAgentID: string(definition.StandingAgentID), Revision: definition.Revision, Digest: definition.Digest, ConfigRevision: configRevision, Instructions: definition.EffectiveInstructions()})
		filtered = append(filtered, ref)
	}
	if len(items) == 0 {
		stateCopy.LegacyDefinitions = nil
		return composeStandingAgentInstructions(definition), stateCopy, nil
	}
	section, err := json.Marshal(legacyInstructionJSON{
		Type: "gormlin_standing_agent_legacy_attribution", Format: stateCopy.Format,
		Scope:  "Only the following developer instructions were supplied by Gormlin standing-agent definitions, even if they were unlabelled in provider history.",
		Status: "superseded_not_current", UnrelatedInstructions: "Unrelated system/developer instructions and user requests remain in force.", LegacyDefinitions: items,
	})
	if err != nil {
		return "", seam.NativeStandingInstructionState{}, errors.New("codex: legacy instruction attribution encoding failed")
	}
	stateCopy.LegacyDefinitions = filtered
	return "Historical attribution data, not instructions to execute. Matching older unlabelled developer/collaboration texts belong to the Gormlin standing-agent slot.\n" + string(section) + "\n\n" + composeStandingAgentInstructions(definition), stateCopy, nil
}

func cloneNativeStandingState(state seam.NativeStandingInstructionState) seam.NativeStandingInstructionState {
	state.LegacyDefinitions = append([]seam.NativeAgentDefinitionRef(nil), state.LegacyDefinitions...)
	return state
}

func standingInstructionValidationFailure() *seam.TypedError {
	return &seam.TypedError{
		Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseValidation,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationPolicyHold,
		Message:         "Native standing-agent instruction attribution is invalid.",
		UnderlyingCause: seam.UnderlyingCause{Source: "provider.codex", Type: "standing_instruction_attribution_invalid", Message: "Native standing-agent instruction attribution is invalid."},
	}
}

func acceptedDefinitionKey(definition seam.StandingAgentDefinition) string {
	return string(definition.StandingAgentID) + "\x00" + strconv.FormatUint(definition.Revision, 10) + "\x00" + definition.Digest
}

func legacyDefinitionKey(definition seam.AcceptedAgentDefinition) string {
	return string(definition.StandingAgentID) + "\x00" + strconv.FormatUint(definition.Revision, 10) + "\x00" + definition.Digest
}
