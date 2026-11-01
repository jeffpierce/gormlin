package conversation

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// uncommittedTurnInput returns the accepted payload (operator input, inbox
// items, provenance) of an operation whose result commits no user message, so
// the result line can carry the only durable copy. A completed turn or one
// that committed a partial pair keeps its input on its message line, and an
// operation with no in-process intent has no input to keep.
func uncommittedTurnInput(result seam.Result) json.RawMessage {
	if result.Outcome == seam.OutcomeCompleted || result.PartialCommitted {
		return nil
	}
	in, ok := dispatchIntentFor(string(result.OperationID))
	if !ok || in.AcceptedJSON == "" {
		return nil
	}
	return json.RawMessage(in.AcceptedJSON)
}

// acceptedFrameFromResultLine restores the accepted frame of a turn from its
// result line, so a reopened conversation shows the words the operator sent.
func acceptedFrameFromResultLine(line TerminalResultLine, conversationID seam.OpaqueID) (seam.ConversationFrame, bool) {
	if len(line.Accepted) == 0 {
		return seam.ConversationFrame{}, false
	}
	var accepted seam.Accepted
	created := line.At
	if json.Unmarshal(line.Accepted, &accepted) == nil && !accepted.CreatedAt.IsZero() {
		created = accepted.CreatedAt
	}
	return seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{FrameID: seam.OpaqueID(digestID(line.EntryID + "\x00accepted")), ConversationID: conversationID},
		OperationID: seam.OpaqueID(line.OperationID), SchemaVersion: seam.SchemaAccepted, EventKey: "accepted",
		Payload: append(json.RawMessage(nil), line.Accepted...), CreatedAt: created}, true
}
