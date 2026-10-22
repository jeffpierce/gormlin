package conversation

import (
	"context"
	"encoding/json"
	"reflect"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.JobSourceAuthority = (*Store)(nil)

// QualifyJobProducer re-reads accepted operation, source provenance, exact
// producing usage, and immutable configuration revision.
func (s *Store) QualifyJobProducer(ctx context.Context, input seam.JobProducer) (seam.JobProducer, seam.JobParent, error) {
	var out seam.JobParent
	if s == nil || s.ledger == nil {
		return seam.JobProducer{}, out, admissionProtocol("job_source_store", "The job source catalog is unavailable.")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.JobProducer{}, out, err
	}
	defer tx.Rollback()
	qualified, parent, err := s.qualifyJobProducerTx(ctx, tx, input)
	if err != nil {
		return seam.JobProducer{}, out, err
	}
	if err := tx.Commit(); err != nil {
		return seam.JobProducer{}, out, err
	}
	return qualified, parent, nil
}

func (s *Store) qualifyJobProducerTx(ctx context.Context, tx *ledger.WriteTx, input seam.JobProducer) (seam.JobProducer, seam.JobParent, error) {
	var parent seam.JobParent
	if input.OperationID == "" || input.UsageAttemptID == "" || input.ToolCallID == "" ||
		input.PrincipalID == "" || input.HostID == "" || input.StandingAgentID == "" ||
		input.ConfigRevision.IsZero() || input.Origin == nil {
		return seam.JobProducer{}, parent, admissionProtocol("job_source_shape", "The accepted job producer coordinates are incomplete.")
	}
	accepted, origin, err := readAcceptedDispatch(ctx, tx, input.OperationID)
	if err != nil {
		return seam.JobProducer{}, parent, err
	}
	normalized := input
	normalizedOrigin := origin
	got := *input.Origin
	got.Endpoint = origin.Endpoint
	if !reflect.DeepEqual(got, origin) {
		return seam.JobProducer{}, parent, admissionConflict("job_source_origin", "The job producer origin differs from accepted provenance.")
	}
	durablePrincipal := origin.Endpoint.PrincipalID
	if origin.Work != nil {
		durablePrincipal = origin.Work.Producer.PrincipalID
	}
	if origin.Endpoint.HostID == "" {
		return seam.JobProducer{}, parent, admissionProtocol("job_source_host", "The accepted work source has no durable host authority.")
	}
	if input.PrincipalID != durablePrincipal || input.OperationID != accepted.OperationID ||
		input.ConversationID != accepted.ConversationID || input.StandingAgentID != accepted.StandingAgentID ||
		input.ConfigRevision.String() != accepted.ConfigRevision.String() || input.Kind != string(origin.Kind) {
		return seam.JobProducer{}, parent, admissionConflict("job_source_acceptance", "The job producer does not match accepted operation authority.")
	}
	if err := requireToolStarted(ctx, tx, input.OperationID, string(input.ToolCallID)); err != nil {
		return seam.JobProducer{}, parent, err
	}
	if input.HostID != origin.Endpoint.HostID {
		if err := qualifyJobProducerExecutor(ctx, tx, s, input.HostID, accepted.OperationID, origin.Endpoint); err != nil {
			return seam.JobProducer{}, parent, err
		}
	}
	if origin.Work != nil {
		if _, err := readWorkProducerKind(ctx, tx, origin.Work.WorkOriginID, origin.Work.OriginOperationID, origin.Work.Producer); err != nil {
			return seam.JobProducer{}, parent, err
		}
		// This tool belongs to its exact accepted invocation, which may be a
		// committed successor. The immutable original remains a separate read.
		invocation, err := ReadQualifiedWorkInvocationTx(ctx, tx, origin.Work.Producer, origin.Work.WorkOriginID, accepted.OperationID, s.transcriptFiles)
		if err != nil {
			return seam.JobProducer{}, parent, err
		}
		if invocation.Invocation.InvocationID != origin.Work.InvocationID || invocation.Invocation.Accepted.OperationID != accepted.OperationID {
			return seam.JobProducer{}, parent, admissionConflict("job_source_invocation", "The accepted work invocation differs from its origin.")
		}
	}
	attribution, projection, err := readTargetUsage(ctx, tx, input.UsageAttemptID, input.OperationID)
	if err != nil {
		return seam.JobProducer{}, parent, err
	}
	policyRenewal := projection.PolicyAuthorization != nil && projection.PolicyAuthorization.Provider != nil
	if attribution.AttemptID != input.UsageAttemptID || attribution.OperationID != accepted.OperationID ||
		attribution.CommandID != accepted.CommandID || attribution.ConversationID != accepted.ConversationID ||
		attribution.StandingAgentID != accepted.StandingAgentID || attribution.MessageID != accepted.MessageID ||
		attribution.MessageGeneration != accepted.MessageGeneration ||
		attribution.HeadID != accepted.ConversationHeadID ||
		attribution.Generation != accepted.ExpectedConversationGeneration ||
		attribution.ConfigRevision.String() != accepted.ConfigRevision.String() ||
		(!policyRenewal && attribution.SelectedBinding != accepted.SelectedBinding) {
		return seam.JobProducer{}, parent, admissionConflict("job_source_usage", "The producing usage is not the accepted provider attempt.")
	}
	if err := qualifyJobSourceReceipt(accepted, attribution, projection); err != nil {
		return seam.JobProducer{}, parent, err
	}
	if accepted.ProviderSnapshot != nil && !policyRenewal &&
		(attribution.CredentialReferenceID != accepted.ProviderSnapshot.CredentialReferenceID ||
			attribution.CredentialGeneration != accepted.ProviderSnapshot.CredentialGeneration) {
		return seam.JobProducer{}, parent, admissionConflict("job_source_credential", "The producing credential generation differs from accepted authority.")
	}
	if projection.Attribution.AttemptID != "" && projection.Attribution.AttemptID != attribution.AttemptID {
		return seam.JobProducer{}, parent, admissionProtocol("job_source_projection", "The producing usage projection is inconsistent.")
	}
	validationAttribution := attribution
	if policyRenewal {
		policyView := projection
		policyView.Attribution = attribution
		if err := qualifyAcceptedPolicyProvider(ctx, tx, accepted, policyView); err != nil {
			return seam.JobProducer{}, parent, err
		}
		if err := qualifyRetainedPolicyOverrides(ctx, tx, policyView); err != nil {
			return seam.JobProducer{}, parent, err
		}
		validationAttribution, err = acceptedProviderValidationAttribution(attribution, accepted)
		if err != nil {
			return seam.JobProducer{}, parent, err
		}
	}
	revision, err := strconv.ParseUint(accepted.ConfigRevision.String(), 10, 64)
	if err != nil || revision == 0 {
		return seam.JobProducer{}, parent, admissionProtocol("job_source_config_revision", "The accepted configuration revision is invalid.")
	}
	snapshot, err := config.ReadRevisionTx(ctx, tx, revision)
	if err != nil {
		return seam.JobProducer{}, parent, err
	}
	var binding seam.WorkBindingIntent
	if accepted.SelectedRouteModel == nil {
		binding, err = config.WorkBindingIntentFor(snapshot.Config, accepted.SelectedBinding.ModelBindingID)
		if err != nil {
			return seam.JobProducer{}, parent, err
		}
		if err := compareAcceptedBinding(accepted.SelectedBinding, binding, validationAttribution); err != nil {
			return seam.JobProducer{}, parent, err
		}
	} else if err := compareAcceptedRouteModel(snapshot.Config, accepted, validationAttribution); err != nil {
		return seam.JobProducer{}, parent, err
	}
	normalized.Origin = &normalizedOrigin
	parent = seam.JobParent{
		OperationID: accepted.OperationID, CommandID: accepted.CommandID, ReceiptID: accepted.ReceiptID,
		UsageAttemptID: input.UsageAttemptID,
		Conversation:   seam.ConversationCoordinate{ConversationID: accepted.ConversationID, StandingAgentID: accepted.StandingAgentID, HeadID: accepted.ConversationHeadID, Generation: accepted.ExpectedConversationGeneration},
		Binding:        binding, RouteModel: accepted.SelectedRouteModel, ConfigRevision: accepted.ConfigRevision,
	}
	if origin.Work != nil {
		id := origin.Work.WorkOriginID
		parent.ParentWorkOriginID = &id
	}
	return normalized, parent, nil
}

func compareAcceptedBinding(selected seam.BindingCoordinate, binding seam.WorkBindingIntent, usage seam.UsageAttribution) error {
	if selected.ModelBindingID != binding.ModelBindingID || selected.AccountID != binding.AccountID ||
		selected.RouteInstanceID != binding.RouteInstanceID || selected.RouteTypeID != binding.RouteTypeID ||
		selected.VendorModelID != binding.VendorModelID || selected.ExecutionMode != binding.ExecutionMode {
		return admissionConflict("job_source_binding", "The accepted binding differs from its immutable configuration snapshot.")
	}
	if usage.Metadata.BillingLaneID != "" && seam.OpaqueID(usage.Metadata.BillingLaneID) != binding.BillingLaneID {
		return admissionConflict("job_source_billing", "The producing usage billing lane differs from accepted binding.")
	}
	// ConfiguredAuthSource is the provider credential class (for example,
	// anthropic-subscription-oauth-oat-ort), while CredentialSourceID is the
	// opaque configured source reference and UsageAttribution.CredentialSource
	// is runtime credential evidence. They are deliberately different domains.
	// The exact configured credential is already pinned by the accepted provider
	// snapshot; retain a direct reference join here as well.
	if usage.CredentialReferenceID != binding.CredentialReferenceID {
		return admissionConflict("job_source_credential_reference", "The producing credential reference differs from accepted binding.")
	}
	return nil
}

// QualifyJobActor validates a current endpoint when supplied. Actor authority
// is separate from producer/source authority and may target another operation.
func (s *Store) QualifyJobActor(ctx context.Context, input seam.JobControlActor) (seam.JobControlActor, error) {
	if s == nil || s.ledger == nil {
		return seam.JobControlActor{}, admissionProtocol("job_actor_store", "The job actor catalog is unavailable.")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.JobControlActor{}, err
	}
	defer tx.Rollback()
	out, err := s.qualifyJobActorTx(ctx, tx, input)
	if err != nil {
		return seam.JobControlActor{}, err
	}
	if err := tx.Commit(); err != nil {
		return seam.JobControlActor{}, err
	}
	return out, nil
}

func (s *Store) qualifyJobActorTx(ctx context.Context, tx *ledger.WriteTx, input seam.JobControlActor) (seam.JobControlActor, error) {
	if input.OperationID == "" {
		if input.Endpoint.EndpointID == "" {
			return seam.JobControlActor{}, admissionProtocol("job_actor_shape", "The job actor has neither endpoint nor accepted operation.")
		}
		if err := requireEndpointTx(ctx, tx, input.Endpoint); err != nil {
			return seam.JobControlActor{}, err
		}
		return input, nil
	}
	if input.ToolCallID == "" {
		return seam.JobControlActor{}, admissionProtocol("job_actor_tool", "An accepted operation actor requires its tool call identity.")
	}
	accepted, origin, err := readAcceptedDispatch(ctx, tx, input.OperationID)
	if err != nil {
		return seam.JobControlActor{}, err
	}
	durablePrincipal := origin.Endpoint.PrincipalID
	if origin.Work != nil {
		durablePrincipal = origin.Work.Producer.PrincipalID
	}
	if err := requireToolStarted(ctx, tx, input.OperationID, string(input.ToolCallID)); err != nil {
		return seam.JobControlActor{}, err
	}
	if input.Endpoint.EndpointID != "" && input.Endpoint != origin.Endpoint {
		return seam.JobControlActor{}, admissionConflict("job_actor_endpoint", "The operation actor endpoint differs from accepted provenance.")
	}
	if input.OperationID != accepted.OperationID || durablePrincipal == "" {
		return seam.JobControlActor{}, admissionConflict("job_actor_operation", "The job actor operation is not accepted source authority.")
	}
	out := input
	out.Endpoint = origin.Endpoint
	if out.Endpoint.EndpointID == "" || out.Endpoint.PrincipalID == "" || out.Endpoint.HostID == "" || out.Endpoint.Generation <= 0 {
		return seam.JobControlActor{}, admissionProtocol("job_actor_host", "The accepted source has no durable host authority.")
	}
	return out, nil
}

func validateJobResultSource(result seam.JobTerminalResult, producer seam.JobProducer, parent seam.JobParent) error {
	if result.SchemaVersion != seam.JobTerminalResultSchema || result.Source.JobID == "" || result.Source.JobAttemptID == "" ||
		result.SourceReceiptID == "" || result.WaiterID == "" || result.Parent.OperationID == "" ||
		result.Outcome == "" || result.ReasonCode == "" || result.ObservedAt.IsZero() {
		return admissionProtocol("job_result_shape", "The terminal job result is incomplete.")
	}
	if !reflect.DeepEqual(result.Parent, parent) || producer.OperationID != parent.OperationID ||
		producer.UsageAttemptID != parent.UsageAttemptID {
		return admissionConflict("job_result_source", "The terminal job result source differs from accepted parent.")
	}
	return nil
}

func decodeJobResultRecord(raw string) (seam.JobResultOutboxRecord, error) {
	var out seam.JobResultOutboxRecord
	if len(raw) > maxJournalPayload || json.Unmarshal([]byte(raw), &out) != nil {
		return out, admissionProtocol("job_result_publication", "The saved job result publication is invalid.")
	}
	return out, nil
}

func jobResultInput(result seam.JobTerminalResult) (seam.Content, error) {
	raw, err := json.Marshal(struct {
		SchemaVersion string                 `json:"schema_version"`
		Result        seam.JobTerminalResult `json:"result"`
	}{seam.JobTerminalResultSchema, result})
	if err != nil || len(raw) > maxJournalPayload {
		return seam.Content{}, admissionProtocol("job_result_bounds", "The terminal job result exceeds its bounded wake size.")
	}
	return seam.TextContent(string(raw)), nil
}
