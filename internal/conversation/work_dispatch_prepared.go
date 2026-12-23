package conversation

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// prepared builds the send of this dispatch: the origin's own input for its
// first invocation, else what waits in the conversation or the host's message
// that opens the next turn of a Jobs task.
func (w *WorkDispatch) prepared(origin dispatchOrigin) (seam.SendCommand, error) {
	raw, _ := json.Marshal(w.command.ClientCapabilities)
	var capabilities seam.ClientCapabilities
	if err := json.Unmarshal(raw, &capabilities); err != nil {
		return seam.SendCommand{}, err
	}
	target := w.command.Target
	input := origin.input
	var inboxIDs []seam.OpaqueID
	var inboxBatch []seam.InboxItem
	if w.command.Sequence > 1 {
		input = seam.InboxContent(w.command.InboxBatch)
		inboxIDs = append([]seam.OpaqueID(nil), w.command.InboxItems...)
		inboxBatch = append([]seam.InboxItem(nil), w.command.InboxBatch...)
		if w.command.HostInput != "" {
			input.Blocks = append(input.Blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: w.command.HostInput})
		}
	}
	return seam.SendCommand{Envelope: seam.Envelope{SchemaVersion: seam.SchemaSendCommand, ConfigRevision: seam.ConfigRevisionInt(int64(w.command.ExpectedConfigRevision))},
		OperatorGrant: origin.operatorGrant.Clone(), CommandID: w.command.CommandID, StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID,
		ConversationHeadID: target.HeadID, ExpectedConversationGeneration: target.Generation, MessageID: w.messageID, MessageGeneration: seam.FirstMessageGeneration,
		ModelBindingID: origin.binding.ModelBindingID, ExecutionMode: workSelectionMode(origin), RouteModel: workRouteIntent(origin.routeModel), Input: input, InboxItems: inboxIDs, InboxBatch: inboxBatch, Stream: w.command.Stream, ClientCapabilities: capabilities,
		Origin: &seam.AcceptedOrigin{Kind: "work", AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: w.owner, ConversationID: target.ConversationID},
			Work: &seam.AcceptedWorkOrigin{WorkOriginID: w.command.WorkOriginID, OriginOperationID: origin.operationID, InvocationID: w.invocationID, OriginKind: origin.kind, Producer: w.producer.identity}}}, nil
}
