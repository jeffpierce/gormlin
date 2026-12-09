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
	lines, err := retainedProducerLines(ctx, files, producer, !qualified && len(targets) == 1)
	if err != nil {
		return seam.JobProducer{}, seam.JobParent{}, jobSourceEvidenceUnavailable()
	}
	var accepted seam.Accepted
	found := false
	for _, line := range lines {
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
		if len(targets) != 1 || !retainedJobToolWitnessLines(lines, producer, targets[0]) {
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
	return seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting, Retryability: seam.RetryAfterUserAction,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message:         "The detached job's original producer evidence is unavailable. Its result remains retained for recovery.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: "job_result_source_evidence_unavailable"}}
}

func retainedProducerLines(ctx context.Context, files *TranscriptFiles, producer seam.JobProducer, toolWitness bool) ([]transcriptFileLine, error) {
	conversation := string(producer.ConversationID)
	if transcriptEvidenceIndexReady {
		return indexedProducerLines(ctx, files, conversation, string(producer.OperationID), toolWitness)
	}
	unlock := files.lockConv(conversation, "job_result_source")
	defer unlock()
	_, path, transcriptID, err := files.state(conversation)
	if err != nil {
		return nil, err
	}
	state, err := readTranscriptFile(path, conversation, transcriptID, true)
	if err != nil {
		return nil, err
	}
	return state.ordered, nil
}

func indexedProducerLines(ctx context.Context, reader transcriptIndexReader, conversation, operation string, toolWitness bool) ([]transcriptFileLine, error) {
	var lines []transcriptFileLine
	err := readTranscriptEvidence(ctx, reader, conversation, "job_result_source", transcriptIndexStrict, func(read *transcriptEvidenceRead) error {
		var admission, assistant transcriptIndexLocator
		var duplicateAssistant bool
		query := transcriptIndexQuery{Posting: transcriptIndexByOperation, Key: operation}
		if err := read.iterate(ctx, query, func(loc transcriptIndexLocator) (bool, error) {
			switch {
			case loc.Kind == "admission":
				if admission.Ordinal != 0 {
					return false, jobSourceEvidenceUnavailable()
				}
				admission = loc
			case toolWitness && loc.Kind == "message" && loc.Role == "assistant":
				duplicateAssistant = assistant.Ordinal != 0
				assistant = loc
			}
			return true, nil
		}); err != nil {
			return err
		}
		if admission.Ordinal == 0 || duplicateAssistant {
			return jobSourceEvidenceUnavailable()
		}
		refs := []transcriptIndexLocator{admission}
		if assistant.Ordinal != 0 {
			if assistant.Ordinal < admission.Ordinal {
				refs = []transcriptIndexLocator{assistant, admission}
			} else {
				refs = append(refs, assistant)
			}
		}
		for _, loc := range refs {
			line, err := read.line(ctx, loc)
			if err != nil {
				return err
			}
			lines = append(lines, line)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return lines, nil
}
