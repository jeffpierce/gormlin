package providerhost

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *ModelAdmin) readRemoveIntent(_ context.Context, _ seam.ProviderModelRemove, _ seam.OpaqueID, _ string) (provideractivation.ProviderCommand, bool, error) {
	return provideractivation.ProviderCommand{}, false, nil
}

func decodeRemoveIntent(r seam.ProviderModelRemove, principal seam.OpaqueID, digest, savedPrincipal, savedDigest, raw string) (provideractivation.ProviderCommand, error) {
	var cmd provideractivation.ProviderCommand
	if savedDigest != digest || savedPrincipal != string(principal) {
		return cmd, modelError(seam.CodeConfigConflict, "model_command_reused")
	}
	if len(raw) > maxModelIntentBytes || json.Unmarshal([]byte(raw), &cmd) != nil || cmd.Config.CommandID != r.CommandID ||
		cmd.Config.ExpectedRevision != r.ExpectedRevision || cmd.Config.Source != "gui" || cmd.Config.Endpoint == nil || cmd.Config.Endpoint.PrincipalID != principal {
		return provideractivation.ProviderCommand{}, modelError(seam.CodeRouteUnavailable, "model_intent_invalid")
	}
	for _, plan := range cmd.Credentials {
		if plan.Enroll != nil || plan.Register != nil || plan.Replace != nil || plan.RequalifyCurrent {
			return provideractivation.ProviderCommand{}, modelError(seam.CodeRouteUnavailable, "model_intent_invalid")
		}
	}
	return cmd, nil
}

// saveRemoveIntent validates the command's shape and returns it; nothing is stored.
func (a *ModelAdmin) saveRemoveIntent(_ context.Context, r seam.ProviderModelRemove, principal seam.OpaqueID, digest string, command provideractivation.ProviderCommand) (provideractivation.ProviderCommand, error) {
	var zero provideractivation.ProviderCommand
	raw, err := json.Marshal(command)
	if err != nil || len(raw) > maxModelIntentBytes {
		return zero, modelError(seam.CodeConfigInvalid, "model_intent_capacity")
	}
	if _, err = decodeRemoveIntent(r, principal, digest, string(principal), digest, string(raw)); err != nil {
		return zero, err
	}
	return command, nil
}
