package conversation

import (
	"context"
	"encoding/json"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// recoverJobProducer accepts a saved qualification only when the immutable
// transcript admission agrees with the job-owned producer and waiter. Legacy
// jobs may use the live authority; absence is a held result, never new proof.
func (s *Store) recoverJobProducer(ctx context.Context, producer seam.JobProducer, parent seam.JobParent, qualified bool, targets ...seam.JobTarget) (seam.JobProducer, seam.JobParent, error) {
	if err := ctx.Err(); err != nil {
		return seam.JobProducer{}, seam.JobParent{}, err
	}
	if !qualified {
		liveProducer, liveParent, err := s.qualifyJobProducer(ctx, producer)
		if err == nil && sameLiveJobParent(parent, liveParent) {
			return liveProducer, parent, nil
		}
	}
	if producer.Origin == nil || producer.OperationID == "" || producer.UsageAttemptID == "" || producer.ToolCallID == "" ||
		producer.OperationID != parent.OperationID || producer.UsageAttemptID != parent.UsageAttemptID ||
		producer.ConversationID != parent.Conversation.ConversationID || producer.StandingAgentID != parent.Conversation.StandingAgentID ||
		!reflect.DeepEqual(producer.ConfigRevision, parent.ConfigRevision) || producer.PrincipalID == "" || parent.CommandID == "" || parent.ReceiptID == "" {
		return seam.JobProducer{}, seam.JobParent{}, jobSourceEvidenceUnavailable()
	}
	var workOrigin *seam.OpaqueID
	if producer.Origin.Work != nil {
		id := producer.Origin.Work.WorkOriginID
		workOrigin = &id
	}
	if !reflect.DeepEqual(workOrigin, parent.ParentWorkOriginID) {
		return seam.JobProducer{}, seam.JobParent{}, jobSourceEvidenceUnavailable()
	}
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return seam.JobProducer{}, seam.JobParent{}, jobSourceEvidenceUnavailable()
	}
	unlock := files.lockConv(string(producer.ConversationID), "job_result_source")
	_, path, transcriptID, err := files.state(string(producer.ConversationID))
	if err != nil {
		unlock()
		return seam.JobProducer{}, seam.JobParent{}, jobSourceEvidenceUnavailable()
	}
	state, err := readTranscriptFile(path, string(producer.ConversationID), transcriptID, true)
	unlock()
	if err != nil {
		return seam.JobProducer{}, seam.JobParent{}, jobSourceEvidenceUnavailable()
	}
	var accepted seam.Accepted
	found := false
	for _, line := range state.ordered {
		if line.Kind != "admission" || line.OperationID != string(producer.OperationID) {
			continue
		}
		if found || line.Origin == nil || !reflect.DeepEqual(*line.Origin, *producer.Origin) || json.Unmarshal(line.Accepted, &accepted) != nil {
			return seam.JobProducer{}, seam.JobParent{}, jobSourceEvidenceUnavailable()
		}
		found = true
	}
	if !found || accepted.OperationID != producer.OperationID || accepted.CommandID != parent.CommandID || accepted.ReceiptID != parent.ReceiptID ||
		accepted.ConversationID != parent.Conversation.ConversationID || accepted.StandingAgentID != parent.Conversation.StandingAgentID ||
		accepted.ConversationHeadID != parent.Conversation.HeadID || accepted.ExpectedConversationGeneration != parent.Conversation.Generation ||
		!reflect.DeepEqual(accepted.ConfigRevision, parent.ConfigRevision) || accepted.State != seam.AcceptanceAccepted ||
		!reflect.DeepEqual(accepted.SelectedRouteModel, parent.RouteModel) {
		return seam.JobProducer{}, seam.JobParent{}, jobSourceEvidenceUnavailable()
	}
	if parent.RouteModel == nil && compareAcceptedBinding(accepted.SelectedBinding, parent.Binding) != nil {
		return seam.JobProducer{}, seam.JobParent{}, jobSourceEvidenceUnavailable()
	}
	if !qualified {
		if len(targets) != 1 || !retainedJobToolWitness(state, producer, targets[0]) {
			return seam.JobProducer{}, seam.JobParent{}, jobSourceEvidenceUnavailable()
		}
		attribution, _, err := readTargetUsage(ctx, producer.UsageAttemptID, producer.OperationID)
		if err != nil || !retainedJobUsageMatches(attribution, accepted, parent, producer) {
			return seam.JobProducer{}, seam.JobParent{}, jobSourceEvidenceUnavailable()
		}
	}
	return producer, parent, nil
}

func sameLiveJobParent(retained, live seam.JobParent) bool {
	// A legacy job may already retain the source row from its original
	// snapshot. Preserve it when live evidence proves every other field.
	if retained.RouteModel == nil && live.RouteModel == nil && live.Binding.CredentialSourceID == "" {
		retained.Binding.CredentialSourceID = ""
	}
	return reflect.DeepEqual(retained, live)
}

func jobSourceEvidenceUnavailable() error {
	return seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting, Retryability: seam.RetryReconcileFirst,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationUserAction,
		Message:         "The detached job's original producer evidence is unavailable. Its result remains retained for recovery.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: "job_result_source_evidence_unavailable"}}
}
