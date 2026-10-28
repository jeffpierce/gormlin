package conversation

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.JobSourceAuthority = (*Store)(nil)

// QualifyJobProducer re-reads accepted operation, source provenance, exact
// producing usage, and immutable configuration revision.
func (s *Store) QualifyJobProducer(ctx context.Context, input seam.JobProducer) (seam.JobProducer, seam.JobParent, error) {
	var out seam.JobParent
	if s == nil {
		return seam.JobProducer{}, out, admissionProtocol("job_source_store", "The job source catalog is unavailable.")
	}
	qualified, parent, err := s.qualifyJobProducerTx(ctx, input)
	if err != nil {
		s.log.Debug("conversation.job_source.producer_refused", "module", "conversation", "operation_id", input.OperationID, "code", admissionErrorCode(err), "cause_type", admissionErrorCause(err))
		return seam.JobProducer{}, out, err
	}
	return qualified, parent, nil
}

func (s *Store) qualifyJobProducerTx(ctx context.Context, input seam.JobProducer) (seam.JobProducer, seam.JobParent, error) {
	var parent seam.JobParent
	if input.OperationID == "" || input.UsageAttemptID == "" || input.ToolCallID == "" ||
		input.StandingAgentID == "" || input.Origin == nil {
		return seam.JobProducer{}, parent, admissionProtocol("job_source_shape", "The accepted job producer coordinates are incomplete.")
	}
	accepted, origin, err := readAcceptedDispatch(ctx, input.OperationID)
	if err != nil {
		return seam.JobProducer{}, parent, err
	}
	normalized := input
	normalizedOrigin := origin
	if err := requireToolStarted(ctx, input.OperationID, string(input.ToolCallID)); err != nil {
		return seam.JobProducer{}, parent, err
	}
	if origin.Work != nil {
		// This tool belongs to its exact accepted invocation, which may be a
		// committed successor. The immutable original remains a separate read.
		invocation, err := ReadQualifiedWorkInvocationTx(ctx, origin.Work.Producer, origin.Work.WorkOriginID, accepted.OperationID)
		if err != nil {
			return seam.JobProducer{}, parent, err
		}
		_ = invocation
	}
	attribution, projection, err := readTargetUsage(ctx, input.UsageAttemptID, input.OperationID)
	if err != nil {
		return seam.JobProducer{}, parent, err
	}
	policyRenewal := projection.PolicyAuthorization != nil && projection.PolicyAuthorization.Provider != nil
	validationAttribution := attribution
	if policyRenewal {
		validationAttribution, err = acceptedProviderValidationAttribution(attribution, accepted)
		if err != nil {
			return seam.JobProducer{}, parent, err
		}
	}
	revision, err := strconv.ParseUint(accepted.ConfigRevision.String(), 10, 64)
	if err != nil || revision == 0 {
		return seam.JobProducer{}, parent, admissionProtocol("job_source_config_revision", "The accepted configuration revision is invalid.")
	}
	snapshot, err := config.ReadRevisionTx(ctx, revision)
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
	return nil
}

// QualifyJobActor validates a current endpoint when supplied. Actor authority
// is separate from producer/source authority and may target another operation.
func (s *Store) QualifyJobActor(ctx context.Context, input seam.JobControlActor) (seam.JobControlActor, error) {
	if s == nil {
		return seam.JobControlActor{}, admissionProtocol("job_actor_store", "The job actor catalog is unavailable.")
	}
	return s.qualifyJobActorTx(ctx, input)
}

func (s *Store) qualifyJobActorTx(ctx context.Context, input seam.JobControlActor) (seam.JobControlActor, error) {
	if input.OperationID == "" {
		return input, nil
	}
	if input.ToolCallID == "" {
		return seam.JobControlActor{}, admissionProtocol("job_actor_tool", "An accepted operation actor requires its tool call identity.")
	}
	_, origin, err := readAcceptedDispatch(ctx, input.OperationID)
	if err != nil {
		return seam.JobControlActor{}, err
	}
	if err := requireToolStarted(ctx, input.OperationID, string(input.ToolCallID)); err != nil {
		return seam.JobControlActor{}, err
	}
	out := input
	out.Endpoint = origin.Endpoint
	return out, nil
}

func validateJobResultSource(result seam.JobTerminalResult, producer seam.JobProducer, parent seam.JobParent) error {
	if result.SchemaVersion != seam.JobTerminalResultSchema || result.Source.JobID == "" || result.Source.JobAttemptID == "" ||
		result.WaiterID == "" || result.Parent.OperationID == "" ||
		result.Outcome == "" || result.ReasonCode == "" || result.ObservedAt.IsZero() {
		return admissionProtocol("job_result_shape", "The terminal job result is incomplete.")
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
