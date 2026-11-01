package conversation

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// acceptedFrameFromAdmission restores the accepted frame of a turn from its
// admission line, so a reopened conversation shows the words the operator
// sent. A result line with no admission line has no input to show.
func acceptedFrameFromAdmission(line AdmissionLine, conversationID seam.OpaqueID) (seam.ConversationFrame, bool) {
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
