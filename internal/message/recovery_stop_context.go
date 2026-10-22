package message

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) stopContext(ctx context.Context, request seam.RecoveryStopRequest) (seam.Conversation, seam.SavedProviderAttempt, seam.CredentialHandle, seam.ProviderRecoveryInspector, *seam.TypedError) {
	c := seam.Conversation{ConversationID: request.ConversationID, HeadID: request.ExpectedHeadID, Generation: request.ExpectedGeneration}
	fail := func(reason string) (seam.Conversation, seam.SavedProviderAttempt, seam.CredentialHandle, seam.ProviderRecoveryInspector, *seam.TypedError) {
		return c, seam.SavedProviderAttempt{}, nil, nil, recoveryFailure(reason, reason)
	}
	transcript, err := a.store.LoadTranscript(ctx, request.ConversationID)
	if err != nil {
		return fail("stop_conversation_unavailable")
	}
	c = transcript.Conversation
	if !recoveryHeadMatches(c, request.ExpectedHeadID, request.ExpectedGeneration) {
		return fail("stop_head_stale")
	}
	if a.recoveryBusy(c.ConversationID) {
		return fail("conversation_operation_active")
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
	if attempt.State != "pending" || attempt.Authority == nil {
		return fail("stop_saved_authority_unavailable")
	}
	if attempt.AcceptedHead != c.HeadID {
		return fail("stop_original_head_changed")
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
