package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// resolveStandingAgent is admission-only. It resolves the definition before
// route/provider selection, then copies the immutable snapshot into the job.
func (a *Authority) resolveStandingAgent(ctx context.Context, revision seam.ConfigRevision, cmd *seam.SendCommand) (*seam.StandingAgentDefinition, *seam.TypedError) {
	if a.standingAgents == nil {
		return nil, nil
	}
	definition, err := a.standingAgents.ResolveStandingAgent(ctx, revision, cmd.StandingAgentID)
	if err != nil {
		var typed *seam.TypedError
		if errors.As(err, &typed) && typed != nil {
			return nil, typed
		}
		return nil, standingAgentError(seam.CodeAgentUnavailable, "definition_resolve_failed", "The selected standing-agent definition is unavailable at this configuration revision.")
	}
	if definition == nil {
		return nil, nil
	}
	if definition.StandingAgentID != cmd.StandingAgentID || definition.Revision == 0 || definition.Digest == "" {
		return nil, standingAgentError(seam.CodeAgentUnavailable, "definition_invalid", "The selected standing-agent definition is invalid at this configuration revision.")
	}
	if !definition.Enabled {
		return nil, standingAgentError(seam.CodeAgentDisabled, "definition_disabled", "The selected standing-agent definition is disabled.")
	}
	copyDefinition := seam.CloneStandingAgentDefinition(definition)
	if failure := a.resolvePalaceInstructions(ctx, copyDefinition); failure != nil {
		return nil, failure
	}
	if cmd.RouteModel == nil && cmd.ModelBindingID == "" && definition.DefaultModelBindingID != "" {
		binding, bindErr := a.standingAgents.ResolveStandingAgentBinding(ctx, revision, definition.DefaultModelBindingID)
		if bindErr != nil {
			var typed *seam.TypedError
			if errors.As(bindErr, &typed) && typed != nil {
				return nil, typed
			}
			return nil, standingAgentError(seam.CodeAgentUnavailable, "default_binding_unavailable", "The standing-agent default model binding is unavailable at this configuration revision.")
		}
		if binding.ModelBindingID != definition.DefaultModelBindingID || !binding.ExecutionMode.Valid() {
			return nil, standingAgentError(seam.CodeAgentUnavailable, "default_binding_unavailable", "The standing-agent default model binding is unavailable at this configuration revision.")
		}
		if cmd.ExecutionMode != "" && cmd.ExecutionMode != binding.ExecutionMode {
			return nil, standingAgentError(seam.CodeAgentUnavailable, "default_binding_mode_conflict", "The standing-agent default model binding conflicts with the requested execution mode.")
		}
		cmd.ModelBindingID = binding.ModelBindingID
		if cmd.ExecutionMode == "" {
			cmd.ExecutionMode = binding.ExecutionMode
		}
	}
	return copyDefinition, nil
}

func standingAgentError(code seam.Code, cause, message string) *seam.TypedError {
	err := seam.TypedError{
		Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetryReconcileFirst,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual,
		Presentation: seam.PresentationOperatorAttention, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "message.standing_agent", Type: cause},
	}
	return &err
}

func acceptedStandingAgent(definition *seam.StandingAgentDefinition) *seam.AcceptedAgentDefinition {
	if definition == nil {
		return nil
	}
	return &seam.AcceptedAgentDefinition{
		StandingAgentID: definition.StandingAgentID,
		Revision:        definition.Revision,
		Digest:          definition.Digest,
		Persona:         seam.ClonePalaceInstructionRef(definition.Persona),
		Role:            seam.ClonePalaceInstructionRef(definition.Role),
	}
}
