package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// unpairedResultFrames returns result frames for the conversation's terminal
// result lines that committed no pair (failed, cancelled, held, interrupted)
// and that no in-process frame already carries. The transcript's result line
// is the durable copy of those terminal frames, so a reopened conversation
// after a restart shows them as it did before. They carry sequence 0: they sit
// at or below the hydration snapshot, as pending frames are meant to.
func unpairedResultFrames(ctx context.Context, files *TranscriptFiles, conversationID seam.OpaqueID, have []seam.ConversationFrame) ([]seam.ConversationFrame, error) {
	if files == nil {
		return nil, nil
	}
	results, committed, admissions, err := files.TerminalResults(ctx, string(conversationID))
	if err != nil {
		return nil, err
	}
	known := map[seam.OpaqueID]bool{}
	for _, f := range have {
		if f.EventKey == "result" {
			known[f.OperationID] = true
		}
	}
	var out []seam.ConversationFrame
	for _, line := range results {
		var result seam.Result
		if committed[line.OperationID] || known[seam.OpaqueID(line.OperationID)] || json.Unmarshal(line.Result, &result) != nil ||
			result.Outcome == seam.OutcomeCompleted {
			continue
		}
		result.Delivery = nil
		payload, err := json.Marshal(result)
		if err != nil {
			return nil, err
		}
		if accepted, ok := acceptedFrameFromAdmission(admissions[line.OperationID], conversationID); ok {
			out = append(out, accepted)
		}
		out = append(out, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{FrameID: seam.OpaqueID(line.EntryID), ConversationID: conversationID},
			OperationID: seam.OpaqueID(line.OperationID), SchemaVersion: seam.SchemaResult, EventKey: "result", Payload: payload, CreatedAt: line.At})
	}
	return out, nil
}
