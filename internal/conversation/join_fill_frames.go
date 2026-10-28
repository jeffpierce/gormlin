package conversation

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Join stubs owned by the frames join agent.

// attachmentByID reads one attachment (in-process endpoints/attachments).
func attachmentByID(_ context.Context, id seam.OpaqueID) (seam.ConversationAttachment, error) {
	return seam.ConversationAttachment{}, joinNeed("attachment "+string(id), "conv-native")
}

// closeAttachment closes the attachment at the given revision and returns it.
func closeAttachment(_ context.Context, id seam.OpaqueID, revision int64) (seam.ConversationAttachment, error) {
	return seam.ConversationAttachment{}, joinNeed("closing attachment "+string(id), "conv-native")
}

// completedHeadReceipts returns the completed receipt of every committed head
// of the conversation up to and including upToGeneration, oldest first. The
// receipts are the result lines of the conversation's transcript.
func completedHeadReceipts(_ context.Context, conversationID string, upToGeneration int64) ([]committedHeadReceipt, error) {
	return nil, joinNeed(fmt.Sprintf("completed receipts of %s up to generation %d from transcript result lines", conversationID, upToGeneration), "transcript leaf")
}

// completedHeadReceiptAt returns the completed receipt at one head and how many
// completed receipts the head has (more than one is ambiguous).
func completedHeadReceiptAt(_ context.Context, conversationID, headID string) (committedHeadReceipt, int, error) {
	return committedHeadReceipt{}, 0, joinNeed(fmt.Sprintf("completed receipt of %s at head %s from transcript result lines", conversationID, headID), "transcript leaf")
}

// completedHeadReceipt returns the completed receipt with the given id when it
// is the completed receipt of that exact head.
func completedHeadReceipt(_ context.Context, conversationID, headID seam.OpaqueID, generation int, receiptID seam.OpaqueID) (seam.Receipt, error) {
	return seam.Receipt{}, joinNeed(fmt.Sprintf("completed receipt %s of %s at head %s generation %d", receiptID, conversationID, headID, generation), "transcript leaf")
}

// lastLocalGUIRouteModel scans the principal's accepted local-GUI sends, newest
// first, and returns the first complete route-model selection (nil if none).
func lastLocalGUIRouteModel(_ context.Context, principalID seam.OpaqueID) (*seam.RouteModelIntent, error) {
	return nil, joinNeed("last accepted local-GUI route model of principal "+string(principalID), "journal leaf")
}

// joinReadReceipt: the operation receipt a result names (was receipts).
func joinReadReceipt(_ context.Context, _, _ seam.OpaqueID) (seam.Receipt, error) {
	return seam.Receipt{}, joinNeeds("an operation's terminal receipt")
}

// joinOperationStreamFrames: the retained stream-event payloads of an operation.
func joinOperationStreamFrames(_ context.Context, _ seam.OpaqueID) ([][]byte, error) {
	return nil, joinNeeds("an operation's retained stream events")
}

// discordFramesHead must return the highest conversation_sequence of the
// conversation's transcript frames. Needs the transcript owner.
func discordFramesHead(_ context.Context, conversation seam.OpaqueID) (int64, error) {
	return 0, fmt.Errorf("conversation: join needed: transcript owner cannot yet report the frame head of conversation %s", conversation)
}

// readDiscordFrames must return up to limit transcript frames of the
// conversation after the given sequence, result bodies hydrated from the
// transcript file. Needs the transcript owner.
func readDiscordFrames(_ context.Context, conversation seam.OpaqueID, after int64, limit int) ([]seam.ConversationFrame, error) {
	return nil, fmt.Errorf("conversation: join needed: transcript owner cannot yet read frames of conversation %s after %d (limit %d)", conversation, after, limit)
}

// appendDiscordDeliveredLine must append the transcript line that records a
// delivered Discord reply with its remote message ids; reply routing is rebuilt
// from those lines at load by calling RegisterDiscordRoute. Needs the
// transcript owner.
func appendDiscordDeliveredLine(delivery seam.DiscordDelivery, remoteMessageIDs []string) error {
	return fmt.Errorf("conversation: join needed: transcript owner cannot yet append the delivered-reply line of delivery %s with %d remote ids", delivery.DeliveryID, len(remoteMessageIDs))
}

// recordAttachmentAcknowledgement: attachments.go must keep an attachment's
// acknowledged sequence in process.
func recordAttachmentAcknowledgement(_ context.Context, coord seam.AttachmentCoordinate, through int64) error {
	return errors.New("join need: attachments.go must record acknowledged sequence for attachment " + string(coord.AttachmentID))
}

// retainedAnswerAttached: attachments.go must say whether the endpoint holds
// an open attachment to the conversation.
func retainedAnswerAttached(_ context.Context, _ seam.SurfaceEndpoint, conversationID string) (bool, error) {
	return false, errors.New("join need: attachments.go must report the open attachment for conversation " + conversationID)
}

// joinFrameDelivery fans a newly appended frame out to live attachments.
// appendCanonicalFrameTx calls it after recording the frame in work.frames.
// The journal leaf's frame store and work.frames must become one store.
func joinFrameDelivery(_ context.Context, _ seam.ConversationFrame) error {
	return joinMissing("frame delivery to live attachments")
}

// workingTurnFrameCoverage reports, for an operation, the newest stream-frame
// sequence captured by its assistant working turns and how many assistant
// turns carry no coverage. The interrupted-turn recovery reads it where it used
// to query source_frame_sequence.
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
