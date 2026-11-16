package message

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) makeUsageAttribution(ctx context.Context, job *dispatchJob, req seam.DispatchRequest, provider providerSnapshot, id seam.OpaqueID) (seam.UsageAttribution, error) {
	if !provider.hasMetadata || req.Credential == nil {
		return seam.UsageAttribution{}, errors.New("usage attribution metadata or exact credential unavailable")
	}
	cmd := job.cmd
	auth := string(req.Credential.AuthClass())
	attr := seam.UsageAttribution{AttemptID: id, OperationID: job.op.operationID, TraceID: job.op.traceID,
		CommandID: cmd.CommandID, MessageID: cmd.MessageID, MessageGeneration: cmd.MessageGeneration,
		ConversationID: cmd.ConversationID, HeadID: cmd.ConversationHeadID, Generation: cmd.ExpectedConversationGeneration,
		StandingAgentID: cmd.StandingAgentID, DispatchOrdinal: len(job.usageAttemptIDs) + 1,
		RequestedBinding: job.binding, SelectedBinding: req.Binding, Metadata: provider.metadata,
		CredentialReferenceID: req.Credential.ReferenceID(), CredentialGeneration: req.Credential.Generation(),
		EffectiveAuthSource: &auth, AuthEvidenceClass: "observed", ConfigRevision: job.op.configRevision, AdmittedAt: time.Now().UTC(),
		SelectedRouteModel: seam.CloneRouteModelCoordinate(req.RouteModel), Purpose: req.Purpose, RequestedBy: job.requestedBy, ReplyMaxTokens: req.MaxTokens}
	if req.RequestSettings != nil && req.RequestSettings.ContextWindowTokens != nil {
		window := *req.RequestSettings.ContextWindowTokens
		attr.ContextWindowTokens = &window
	}
	attr.FullInputWindow = req.RequestSettings != nil && req.RequestSettings.FullInputWindow
	policy := contextbudget.FromSettings(&job.op.generalSettings.ContextCompaction).Settings()
	attr.ContextCompaction = &policy
	a.retainModelWindow(ctx, &attr)
	if source, ok := req.Credential.(seam.CredentialSource); ok {
		attr.CredentialSource = source.SourceIdentity()
	}
	if req.Continuation != nil {
		decision := req.Continuation.Decision
		attr.NativeContextMode, attr.SourceReceiptID, attr.ProviderSession = decision.Mode, decision.SourceReceipt, decision.Session
	}
	return attr, nil
}
