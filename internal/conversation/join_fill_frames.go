package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Frames, attachments and the transcript reads the conversation's surfaces
// share. Frames are the one in-process store in frame_store.go; attachments
// are conv-native's live state; durable facts are transcript lines.

// attachmentByID reads one attachment from the in-process attachments.
func attachmentByID(_ context.Context, id seam.OpaqueID) (seam.ConversationAttachment, error) {
	a, ok := liveAttachmentByID(id)
	if !ok {
		slog.Debug("attachment unknown", "module", "conversation", "attachment_id", id, "decision", "refused")
		return a, catalogError(seam.CodeAttachmentStale, "attachment_missing", "The conversation attachment is not open in this process.")
	}
	return a, nil
}

// closeAttachment closes the attachment at the given revision and returns it.
// A changed revision or an already closed attachment is stale.
func closeAttachment(_ context.Context, id seam.OpaqueID, revision int64) (seam.ConversationAttachment, error) {
	live.mu.Lock()
	a, ok := live.attachments[id]
	if !ok || a.Revision != revision || a.Closed {
		live.mu.Unlock()
		slog.Debug("attachment close refused", "module", "conversation", "attachment_id", id, "expected_revision", revision, "known", ok)
		return seam.ConversationAttachment{}, catalogError(seam.CodeAttachmentStale, "attachment_mismatch", "The exact conversation attachment is closed or has changed.")
	}
	a.Closed, a.Revision = true, a.Revision+1
	closed := *a
	live.mu.Unlock()
	slog.Debug("attachment closed", "module", "conversation", "attachment_id", id, "revision", closed.Revision, "conversation_id", closed.ConversationID)
	return closed, nil
}

// recordAttachmentAcknowledgement keeps the attachment's delivered watermark.
func recordAttachmentAcknowledgement(_ context.Context, coord seam.AttachmentCoordinate, through int64) error {
	if !liveAcknowledgeAttachment(coord.AttachmentID, coord.AttachmentRevision, through) {
		return catalogError(seam.CodeAttachmentStale, "attachment_mismatch", "The exact conversation attachment is closed or has changed.")
	}
	return nil
}

// retainedAnswerAttached reports whether the exact open endpoint incarnation
// of this principal and host holds an open attachment to the conversation.
func retainedAnswerAttached(_ context.Context, endpoint seam.SurfaceEndpoint, conversationID string) (bool, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	saved, ok := live.endpoints[endpoint.EndpointID]
	if !ok || saved.closed || saved.endpoint.Generation != endpoint.Generation ||
		saved.endpoint.PrincipalID != endpoint.PrincipalID || saved.endpoint.HostID != endpoint.HostID {
		return false, nil
	}
	for _, a := range live.attachments {
		if a.EndpointID == endpoint.EndpointID && a.EndpointGeneration == endpoint.Generation &&
			string(a.ConversationID) == conversationID && !a.Closed {
			return true, nil
		}
	}
	return false, nil
}

// committedHeadReceipt is the completed receipt of one committed head as the
// native catalog and checkpoint checks read it.
type committedHeadReceipt struct {
	generation     int64
	standingAgent  string
	operationID    string
	configRevision int64
	receiptID      string
	raw            string
}

// completedHeadReceiptAt returns the completed receipt at one head and how many
// completed receipts the head has. Receipts were deleted with the ledger and
// the result line does not carry the native session, home or credential, so
// native catalog refresh and native context checkpoints cannot qualify.
func completedHeadReceiptAt(_ context.Context, conversationID, headID string) (committedHeadReceipt, int, error) {
	return committedHeadReceipt{}, 0, fmt.Errorf("conversation: join needs a home for the completed native session of %s at head %s (receipts are deleted; the result line has no provider session)", conversationID, headID)
}

// completedHeadReceipt returns the completed receipt with the given id when it
// is the completed receipt of that exact head. See completedHeadReceiptAt.
func completedHeadReceipt(_ context.Context, conversationID, headID seam.OpaqueID, generation int, receiptID seam.OpaqueID) (seam.Receipt, error) {
	return seam.Receipt{}, fmt.Errorf("conversation: join needs a home for the completed native session %s of %s at head %s generation %d (receipts are deleted)", receiptID, conversationID, headID, generation)
}

// lastLocalGUIRouteModel scans the principal's accepted local-GUI sends of
// this process, newest first, and returns the first complete route-model
// selection (nil if none).
func lastLocalGUIRouteModel(_ context.Context, principalID seam.OpaqueID) (*seam.RouteModelIntent, error) {
	journal.mu.Lock()
	intents := make([]dispatchIntent, 0, len(journal.intents))
	for _, in := range journal.intents {
		intents = append(intents, *in)
	}
	journal.mu.Unlock()
	sort.Slice(intents, func(i, j int) bool {
		if !intents[i].AcceptedAt.Equal(intents[j].AcceptedAt) {
			return intents[i].AcceptedAt.After(intents[j].AcceptedAt)
		}
		return intents[i].OperationID > intents[j].OperationID
	})
	for _, in := range intents {
		var origin struct {
			Origin   *seam.AcceptedOrigin `json:"origin"`
			Endpoint seam.SurfaceEndpoint `json:"endpoint"`
		}
		if json.Unmarshal([]byte(in.OriginJSON), &origin) != nil || origin.Origin == nil || origin.Origin.Kind != "local-gui" ||
			origin.Endpoint.PrincipalID != principalID {
			continue
		}
		var accepted struct {
			OperationID seam.OpaqueID              `json:"operation_id"`
			State       seam.AcceptanceState       `json:"state"`
			RouteModel  *seam.RouteModelCoordinate `json:"selected_route_model"`
		}
		if json.Unmarshal([]byte(in.AcceptedJSON), &accepted) != nil || string(accepted.OperationID) != in.OperationID || accepted.State != seam.AcceptanceAccepted {
			slog.Debug("conversation.model_choice.intent_skipped", "module", "conversation", "operation_id", in.OperationID, "reason", "malformed_or_incomplete_acceptance")
			continue
		}
		if accepted.RouteModel != nil && accepted.RouteModel.RouteModelIntent.Complete() {
			choice := accepted.RouteModel.RouteModelIntent
			return &choice, nil
		}
		slog.Debug("conversation.model_choice.intent_skipped", "module", "conversation", "operation_id", in.OperationID, "reason", "binding_only_or_incomplete_route_model")
	}
	return nil, nil
}

// joinOperationStreamFrames: the retained stream-event payloads of an
// operation, in sequence order.
func joinOperationStreamFrames(_ context.Context, operationID seam.OpaqueID) ([][]byte, error) {
	list := operationFrames(operationID, seam.SchemaStreamEvent)
	out := make([][]byte, len(list))
	for i, f := range list {
		out[i] = f.Payload
	}
	return out, nil
}

// discordFramesHead is the conversation's newest frame sequence.
func discordFramesHead(_ context.Context, conversation seam.OpaqueID) (int64, error) {
	return journalLatestSequence(string(conversation)), nil
}

// readDiscordFrames returns up to limit frames of the conversation after the
// given sequence, result bodies read from the transcript file.
func readDiscordFrames(ctx context.Context, conversation seam.OpaqueID, after int64, limit int) ([]seam.ConversationFrame, error) {
	list := journalFramesAfter(string(conversation), after)
	if len(list) > limit {
		list = list[:limit]
	}
	files, err := settledFiles()
	if err != nil {
		return nil, err
	}
	if err := hydrateResultFramesFromReader(ctx, files, list); err != nil {
		return nil, err
	}
	return list, nil
}

// workingTurnFrameCoverage reports, for an operation, the newest stream-frame
// sequence captured by its assistant working turns and how many assistant
// turns carry no coverage.
func workingTurnFrameCoverage(operation seam.OpaqueID) (maxSequence int64, uncovered int) {
	work.mu.Lock()
	defer work.mu.Unlock()
	maxSequence = -1
	for _, item := range work.turns[operation] {
		if item.turn.Role != seam.WorkingTurnAssistant {
			continue
		}
		if item.frameCutoff < 0 {
			uncovered++
		} else if item.frameCutoff > maxSequence {
			maxSequence = item.frameCutoff
		}
	}
	return maxSequence, uncovered
}
