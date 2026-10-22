package message

import (
	"context"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

func (a *Authority) AdoptRecovery(ctx context.Context, request seam.RecoveryAdoptRequest) (seam.RecoveryAdoptReply, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	reply := seam.RecoveryAdoptReply{CommandID: request.CommandID, ConversationID: request.ConversationID, HeadID: request.ExpectedHeadID, Generation: request.ExpectedGeneration, Outcome: "held"}
	reply.Attempt.AttemptOperationID = request.AttemptOperationID
	if request.CommandID == "" || request.SnapshotID == "" || request.ObservationID == "" || request.AttemptOperationID == "" {
		return reply, fmt.Errorf("adoption action identity incomplete")
	}
	store, ok := a.store.(seam.RecoveryAdoptionStore)
	if !ok {
		return reply, fmt.Errorf("adoption store unavailable")
	}
	prior, err := store.LoadRecoveryAdoption(ctx, request.CommandID)
	if err != nil {
		return reply, err
	}
	if prior != nil {
		if prior.Request != request {
			return reply, fmt.Errorf("adoption command identity was reused")
		}
		return prior.Reply, nil
	}
	if !a.reserveRecovery(request.ConversationID) {
		reply.Error = recoveryFailure("conversation_operation_active", "This conversation has an active operation or recovery action.")
		return reply, nil
	}
	defer a.releaseRecovery(request.ConversationID)
	c, attempt, handle, reader, failure := a.adoptionContext(ctx, seam.RecoveryPreviewRequest{ConversationID: request.ConversationID, ExpectedHeadID: request.ExpectedHeadID, ExpectedGeneration: request.ExpectedGeneration, AttemptOperationID: request.AttemptOperationID})
	reply.HeadID, reply.Generation = c.HeadID, c.Generation
	if failure != nil {
		reply.Error = failure
		return reply, nil
	}
	snapshot, err := store.LoadRecoveryPreview(ctx, request.SnapshotID)
	if err != nil {
		return reply, err
	}
	if snapshot.AttemptOperationID != request.AttemptOperationID || snapshot.ConversationID != request.ConversationID || snapshot.HeadID != c.HeadID || snapshot.Generation != c.Generation || snapshot.ObservationID != request.ObservationID {
		reply.Error = recoveryFailure("adoption_preview_stale", "The preview does not belong to this attempt and saved head; preview again.")
		return reply, nil
	}
	recovered := reader.ReadCompleted(ctx, attempt, handle)
	view, failure, err := a.classifyAdoption(ctx, c, attempt, handle, recovered)
	reply.Attempt = view
	if err != nil {
		return reply, err
	}
	if failure != nil {
		reply.Error = failure
		return reply, nil
	}
	digest, err := recoveryDigest(recovered)
	if err != nil {
		return reply, err
	}
	if !snapshot.Recovered.Complete || digest != snapshot.Digest {
		reply.Error = recoveryFailure("adoption_preview_changed", "The provider response or its projection changed; review a fresh preview before saving.")
		return reply, nil
	}
	eventID := seam.NewOpaqueID()
	revision, err := a.acceptanceRevision(ctx)
	if err != nil {
		return reply, err
	}
	receipt := a.adoptionReceipt(request, attempt, snapshot, eventID, revision)
	reply, err = store.AdoptCompletedAttempt(ctx, seam.RecoveryAdoptionCommit{EventID: eventID, Request: request, Snapshot: snapshot, Attempt: attempt, View: view, Receipt: receipt})
	if err != nil {
		return reply, err
	}
	a.log.Info("message: completed reply adopted", "module", "message", "operation_id", receipt.OperationID, "trace_id", receipt.TraceID, "source_operation_id", attempt.OperationID, "command_id", request.CommandID, "snapshot_id", snapshot.SnapshotID, "receipt_id", reply.ReceiptID, "recovery_event_id", reply.RecoveryEventID, "head_id", reply.HeadID, "generation", reply.Generation, "paid_send", false)
	return reply, nil
}

func (a *Authority) adoptionReceipt(request seam.RecoveryAdoptRequest, attempt seam.SavedProviderAttempt, snapshot seam.RecoveryPreviewSnapshot, eventID seam.OpaqueID, revision seam.ConfigRevision) seam.Receipt {
	now := time.Now().UTC()
	operationID, traceID := seam.NewOpaqueID(), seam.NewOpaqueID()
	parent := attempt.OperationID
	binding := attempt.Authority.Binding
	reference, credentialGeneration := attempt.Authority.CredentialReferenceID, attempt.Authority.CredentialGeneration
	sourceReceipt := attempt.Authority.ReceiptID
	if attempt.LocalOutcome == "unrecorded" {
		sourceReceipt = ""
	}
	return seam.Receipt{
		NativeHome:           attempt.Authority.NativeHome,
		AgentDefinition:      attempt.Authority.AgentDefinition,
		NativeCatalogRefresh: attempt.Decision.NativeCatalogRefresh,
		Envelope: seam.Envelope{SchemaVersion: seam.SchemaReceipt, OperationID: operationID, TraceID: traceID, CreatedAt: now, ConfigRevision: revision,
			Actor: seam.ActorOperator, Redaction: seam.StandardRedaction(), Causal: seam.Causal{CausalID: seam.NewOpaqueID(), ParentOperationID: &parent, CommandID: request.CommandID,
				ConversationID: request.ConversationID, ConversationHeadID: request.ExpectedHeadID, MessageID: attempt.Command.MessageID, MessageGeneration: attempt.Command.MessageGeneration,
				RouteInstanceID: &binding.RouteInstanceID, RouteGeneration: &binding.RouteGeneration, EmittedBy: string(seam.ModuleMessage)}},
		ReceiptID: seam.NewOpaqueID(), CommandID: request.CommandID, Outcome: seam.OutcomeCompleted, IntendedBinding: binding, ActualBinding: &binding, IntendedRouteModel: attempt.Authority.RouteModel, ActualRouteModel: attempt.Authority.RouteModel, RouteGeneration: &binding.RouteGeneration,
		CredentialReferenceID: &reference, CredentialGeneration: &credentialGeneration, ProviderSession: &attempt.Session,
		Billing: unknownBilling(), Fallback: seam.Fallback{Decision: string(seam.FallbackNotApplicable)},
		Resumption: seam.Resumption{Status: "adopt_completed", Decision: "adopt_completed", SourceGeneration: &request.ExpectedGeneration},
		Continuation: &seam.ContinuationDecision{NativeHome: attempt.Authority.NativeHome, Mode: "adopt_completed", Reason: "recovered_completed_attempt", SourceHead: request.ExpectedHeadID, SourceGeneration: request.ExpectedGeneration,
			SourceReceipt: attempt.Decision.SourceReceipt, CredentialSource: attempt.Decision.CredentialSource, Session: &attempt.Session, RecoveryEventID: attempt.Decision.RecoveryEventID},
		Recovery: &seam.RecoveryReceiptEvidence{SourceOperationID: attempt.OperationID, SourceCommandID: attempt.Command.CommandID, SourceReceiptID: sourceReceipt, SnapshotID: snapshot.SnapshotID, EventID: eventID, Digest: snapshot.Digest},
		Timing:   seam.Timing{AcceptedAt: now, TerminalAt: &now}, Evidence: []seam.Evidence{{Source: "gormlin.recovery", ProviderStatus: "completed_response_adopted_without_provider_send", RedactionStatus: "redacted"}},
	}
}
