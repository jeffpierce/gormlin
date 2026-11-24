package message

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) stopContext(ctx context.Context, request seam.RecoveryStopRequest) (seam.Conversation, seam.SavedProviderAttempt, seam.CredentialHandle, seam.ProviderRecoveryInspector, *seam.TypedError) {
	c := seam.Conversation{ConversationID: request.ConversationID}
	fail := func(reason string) (seam.Conversation, seam.SavedProviderAttempt, seam.CredentialHandle, seam.ProviderRecoveryInspector, *seam.TypedError) {
		return c, seam.SavedProviderAttempt{}, nil, nil, recoveryFailure(reason, reason)
	}
	store, err := a.recoveryStore()
	if err != nil {
		return fail("stop_store_unavailable")
	}
	attempts, err := store.LoadRecoveryAttempts(ctx, c.ConversationID, request.AttemptOperationID)
	if err != nil || len(attempts) != 1 {
		return fail("stop_attempt_unavailable")
	}
	attempt := attempts[0]
	// Use the accepted coordinates for the pre-effect record. The current
	// transcript coordinates are read for the result after the provider call.
	c.HeadID = attempt.AcceptedHead
	if attempt.Command != nil {
		c.Generation = attempt.Command.ExpectedConversationGeneration
	}
	if attempt.State != "pending" || attempt.Authority == nil {
		return fail("stop_saved_authority_unavailable")
	}
	if savedManagedAttempt(attempt) {
		resolved, failure := a.resolveManagedRecovery(ctx, attempt)
		if failure != nil {
			return c, attempt, nil, nil, failure
		}
		return c, attempt, resolved.Credential, resolved.Provider, nil
	}
	if a.runtime != nil {
		return fail("saved_runtime_generation_unavailable")
	}
	binding := attempt.Authority.Binding
	if current, exists := a.catalog[binding.ModelBindingID]; !exists || current != binding {
		return fail("saved_binding_changed")
	}
	resolver, inspector := a.resolvers[binding.ModelBindingID], a.recoveryInspectors[binding.ModelBindingID]
	if resolver == nil || inspector == nil {
		return fail("stop_route_unavailable")
	}
	if _, ok := inspector.(seam.ProviderRecoveryStopper); !ok {
		return fail("stop_route_unsupported")
	}
	handle, err := resolver.Resolve(ctx)
	if err != nil {
		return fail("saved_credential_unavailable")
	}
	return c, attempt, handle, inspector, nil
}
