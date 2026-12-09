package conversation

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A completed host exec result in a retained assistant working sequence can
// prove a pre-marker job source. Provider assistant parts cannot supply tool
// results; operator inbox turns carry control links and are never this shape.
func retainedJobToolWitness(state *transcriptFileState, producer seam.JobProducer, target seam.JobTarget) bool {
	return retainedJobToolWitnessLines(state.ordered, producer, target)
}

func retainedJobToolWitnessLines(lines []transcriptFileLine, producer seam.JobProducer, target seam.JobTarget) bool {
	if target.JobID == "" || target.JobAttemptID == "" {
		return false
	}
	var turns *seam.WorkingTurnSequence
	for _, line := range lines {
		if line.Kind != "message" || line.Role != "assistant" || line.OperationID != string(producer.OperationID) || line.Message == nil {
			continue
		}
		if turns != nil || line.Message.WorkingTurns == nil {
			return false
		}
		turns = line.Message.WorkingTurns
	}
	if turns == nil {
		return false
	}
	callCount, resultCount := 0, 0
	var callSeq, resultSeq, lastSeq uint64
	var seenTurn bool
	for _, turn := range turns.Turns {
		if seenTurn && turn.Sequence <= lastSeq {
			return false
		}
		seenTurn, lastSeq = true, turn.Sequence
		for _, block := range turn.Content.Blocks {
			if block.ToolCall != nil && block.ToolCall.ID == producer.ToolCallID {
				if turn.Sequence == 0 || turn.SourceUsageAttemptID != producer.UsageAttemptID || turn.Role != seam.WorkingTurnAssistant || block.Type != seam.ContentBlockToolUse || block.ToolCall.Name != "exec" {
					return false
				}
				callCount++
				callSeq = turn.Sequence
			}
			if block.ToolResult != nil && block.ToolResult.ToolCallID == producer.ToolCallID {
				if turn.Sequence == 0 || turn.SourceUsageAttemptID != producer.UsageAttemptID || turn.Role != seam.WorkingTurnUser || len(turn.ControlLinks) != 0 || len(turn.Content.Blocks) != 1 ||
					block.Type != seam.ContentBlockToolResult || !jobResultNamesTarget(block.ToolResult.Content, target) {
					return false
				}
				resultCount++
				resultSeq = turn.Sequence
			}
		}
	}
	return callCount == 1 && resultCount == 1 && resultSeq > callSeq
}

func jobResultNamesTarget(content seam.Content, target seam.JobTarget) bool {
	if len(content.Blocks) != 1 {
		return false
	}
	block := content.Blocks[0]
	if block.Type != seam.ContentBlockText {
		return false
	}
	match := func(raw []byte) bool {
		var found struct {
			JobID        seam.OpaqueID `json:"job_id"`
			JobAttemptID seam.OpaqueID `json:"job_attempt_id"`
		}
		return json.Unmarshal(raw, &found) == nil && found.JobID == target.JobID && found.JobAttemptID == target.JobAttemptID
	}
	if len(block.Data) > 0 && !match(block.Data) {
		return false
	}
	if block.Text != "" && !match([]byte(block.Text)) {
		return false
	}
	return len(block.Data) > 0 || block.Text != ""
}

// Finished usage lines retain these fields across restart. Fields not retained
// on that line, including the old credential source row, are not invented.
func retainedJobUsageMatches(a seam.UsageAttribution, accepted seam.Accepted, parent seam.JobParent, producer seam.JobProducer) bool {
	if accepted.SelectedBinding.ExecutionMode != seam.ExecutionModeOrdinary || a.AttemptID != producer.UsageAttemptID || a.OperationID != producer.OperationID || a.ConversationID != producer.ConversationID ||
		a.StandingAgentID != producer.StandingAgentID || !samePolicyBinding(a.SelectedBinding, accepted.SelectedBinding) ||
		a.CredentialReferenceID == "" || a.CredentialGeneration <= 0 || a.Metadata.BillingLaneID == "" {
		return false
	}
	if snapshot := accepted.ProviderSnapshot; snapshot != nil && (a.Metadata.VendorID == "" || a.Metadata.IntendedClass == "" ||
		a.Metadata.VendorID != snapshot.Metadata.VendorID || a.Metadata.IntendedClass != snapshot.Metadata.IntendedClass) {
		return false
	}
	if parent.RouteModel != nil {
		return a.CredentialReferenceID == parent.RouteModel.CredentialReference && a.Metadata.BillingLaneID == string(parent.RouteModel.BillingLaneID)
	}
	return a.CredentialReferenceID == parent.Binding.CredentialReferenceID && a.Metadata.BillingLaneID == string(parent.Binding.BillingLaneID)
}
