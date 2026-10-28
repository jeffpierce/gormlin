package codex

import (
	"errors"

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

// composeNativeStandingInstructions wraps the current definition for the
// native thread and returns the state to record with the session.
func composeNativeStandingInstructions(definition string, state seam.NativeStandingInstructionState) (string, seam.NativeStandingInstructionState, error) {
	if state.Format == "" {
		state.Format = seam.NativeStandingInstructionFormat
	}
	if state.Format != seam.NativeStandingInstructionFormat {
		return "", seam.NativeStandingInstructionState{}, errors.New("codex: native standing instruction format is unknown")
	}
	return composeStandingAgentInstructions(definition), state, nil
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
