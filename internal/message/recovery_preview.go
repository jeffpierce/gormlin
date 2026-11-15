package message

import (
	"context"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/recoveryevidence"
	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

func (a *Authority) PreviewRecovery(ctx context.Context, request seam.RecoveryPreviewRequest) (seam.RecoveryPreviewReply, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	reply := seam.RecoveryPreviewReply{ConversationID: request.ConversationID, HeadID: request.ExpectedHeadID, Generation: request.ExpectedGeneration, UnsupportedItemTypes: []string{}}
	reply.Attempt.AttemptOperationID = request.AttemptOperationID
	c, attempt, handle, reader, failure := a.adoptionContext(ctx, request)
	reply.HeadID, reply.Generation = c.HeadID, c.Generation
	if failure != nil {
		reply.Error = failure
		return reply, nil
	}
	recovered := a.readCompletedRecovery(ctx, reader, attempt, handle)
	view, failure, err := a.classifyAdoption(ctx, c, attempt, handle, recovered)
	if err != nil {
		return reply, err
	}
	reply.Attempt, reply.Error, reply.Response = view, failure, recovered.Response
	reply.ProjectionComplete, reply.UnsupportedItemTypes = recovered.Complete, recovered.Unsupported
	if reply.UnsupportedItemTypes == nil {
		reply.UnsupportedItemTypes = []string{}
	}
	store, ok := a.store.(seam.RecoveryAdoptionStore)
	if !ok {
		return reply, fmt.Errorf("adoption store unavailable")
	}
	digest, err := recoveryDigest(recovered)
	if err != nil {
		return reply, err
	}
	snapshot := seam.RecoveryPreviewSnapshot{SnapshotID: seam.NewOpaqueID(), AttemptOperationID: attempt.OperationID, ConversationID: c.ConversationID,
		HeadID: c.HeadID, Generation: c.Generation, ObservationID: view.ObservationID, CreatedAt: view.ObservedAt, Digest: digest, Recovered: recovered}
	if err := store.SaveRecoveryPreview(ctx, snapshot); err != nil {
		return reply, err
	}
	reply.SnapshotID = snapshot.SnapshotID
	if failure == nil {
		reply.Attempt.AvailableActions = append(reply.Attempt.AvailableActions, "adopt_completed")
	}
	a.log.Info("message: recovery preview retained", "module", "message", "operation_id", attempt.OperationID, "snapshot_id", snapshot.SnapshotID, "digest", digest, "item_count", len(recovered.Items), "projection_complete", recovered.Complete, "unsupported_item_types", recovered.Unsupported, "reason", recovered.Reason)
	return reply, nil
}

func (a *Authority) adoptionContext(ctx context.Context, request seam.RecoveryPreviewRequest) (seam.Conversation, seam.SavedProviderAttempt, seam.CredentialHandle, seam.ProviderCompletedReader, *seam.TypedError) {
	c := seam.Conversation{ConversationID: request.ConversationID, HeadID: request.ExpectedHeadID, Generation: request.ExpectedGeneration}
	fail := func(reason string) (seam.Conversation, seam.SavedProviderAttempt, seam.CredentialHandle, seam.ProviderCompletedReader, *seam.TypedError) {
		return c, seam.SavedProviderAttempt{}, nil, nil, recoveryFailure(reason, reason)
	}
	if request.AttemptOperationID == "" {
		return fail("adoption_attempt_required")
	}
	transcript, err := a.store.LoadTranscript(ctx, request.ConversationID)
	if err != nil {
		return fail("adoption_conversation_unavailable")
	}
	c = transcript.Conversation
	if !recoveryHeadMatches(c, request.ExpectedHeadID, request.ExpectedGeneration) {
		return fail("adoption_head_stale")
	}
	if a.recoveryBusy(c.ConversationID) {
		return fail("conversation_operation_active")
	}
	store, err := a.recoveryStore()
	if err != nil {
		return fail("adoption_store_unavailable")
	}
	attempts, err := store.LoadRecoveryAttempts(ctx, c.ConversationID, request.AttemptOperationID)
	if err != nil || len(attempts) != 1 {
		return fail("adoption_attempt_unavailable")
	}
	attempt := attempts[0]
	if attempt.State != "pending" || attempt.Authority == nil || attempt.Command == nil {
		return fail("adoption_original_input_or_authority_unavailable")
	}
	if attempt.AcceptedHead != c.HeadID || attempt.Command.ExpectedConversationGeneration != c.Generation {
		return fail("adoption_requires_original_accepted_head")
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
		return fail("adoption_saved_binding_changed")
	}
	resolver := a.resolvers[binding.ModelBindingID]
	reader, ok := a.recoveryInspectors[binding.ModelBindingID].(seam.ProviderCompletedReader)
	if resolver == nil || !ok {
		return fail("adoption_route_unavailable")
	}
	handle, err := resolver.Resolve(ctx)
	if err != nil {
		return fail("adoption_saved_credential_unavailable")
	}
	return c, attempt, handle, reader, nil
}

func (a *Authority) classifyAdoption(ctx context.Context, c seam.Conversation, attempt seam.SavedProviderAttempt, handle seam.CredentialHandle, recovered seam.RecoveredProviderResponse) (seam.RecoveryAttemptView, *seam.TypedError, error) {
	evidence := seam.RecoveryEvidence{Attempt: attempt, Conversation: c, Credential: handle, Observation: recovered.Observation}
	classifier, ok := a.classifier.(seam.RecoveryClassifier)
	if !ok {
		return seam.RecoveryAttemptView{}, nil, fmt.Errorf("recovery classifier unavailable")
	}
	adoptionClassifier, ok := a.classifier.(seam.RecoveryAdoptionClassifier)
	if !ok {
		return seam.RecoveryAttemptView{}, nil, fmt.Errorf("adoption classifier unavailable")
	}
	view := classifier.ClassifyRecovery(ctx, evidence)
	view.ObservationID, view.ObservedAt = seam.NewOpaqueID(), time.Now().UTC()
	store, err := a.recoveryStore()
	if err != nil {
		return view, nil, err
	}
	if err := store.SaveRecoveryObservation(ctx, c, attempt.OperationID, recovered.Observation, view); err != nil {
		return view, nil, err
	}
	return view, adoptionClassifier.ClassifyAdoption(ctx, seam.RecoveryAdoptionEvidence{RecoveryEvidence: evidence, Recovered: recovered}), nil
}

func recoveryDigest(recovered seam.RecoveredProviderResponse) (string, error) {
	return recoveryevidence.Digest(recovered)
}
