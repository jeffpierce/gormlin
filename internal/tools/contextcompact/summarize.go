package contextcompact

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// savedSummary names the checkpoint that answered a repeated summarize request.
// It carries identity and coverage only, never summary text.
type savedSummary struct {
	CheckpointID           seam.OpaqueID `json:"checkpoint_id"`
	SavedAt                string        `json:"saved_at"`
	ConversationID         seam.OpaqueID `json:"conversation_id"`
	CoveredGeneration      int           `json:"covered_generation"`
	WorkingOperationID     seam.OpaqueID `json:"working_operation_id,omitempty"`
	CoveredWorkingSequence uint64        `json:"covered_working_sequence,omitempty"`
}

const alreadySummarizedNote = "This operation already saved this summary and no tool result or new input has reached it since, " +
	"so the host did not summarize again: a second summary would only shorten the first. Continue the user's work. " +
	"After a tool result or new input, a summarize request summarizes again."

func alreadySummarized(action string, requestID seam.OpaqueID, saved seam.ContextCheckpointFact) response {
	return response{Action: action, Phase: "already_summarized", RequestID: requestID, Note: alreadySummarizedNote,
		Checkpoint: &savedSummary{CheckpointID: saved.ID, SavedAt: saved.CreatedAt.UTC().Format(time.RFC3339Nano),
			ConversationID: saved.ConversationID, CoveredGeneration: saved.CoveredGeneration,
			WorkingOperationID: saved.WorkingOperationID, CoveredWorkingSequence: saved.CoveredWorkingSequence}}
}
