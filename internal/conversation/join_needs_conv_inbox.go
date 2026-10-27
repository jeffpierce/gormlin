package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Wave B join needs of the conv-inbox leaf: things owned by other groups that
// do not exist yet. Each returns an error naming what is missing.

// requireNoSiblingDispatch must fail with a conversation-busy error when any
// other accepted operation is active in the conversation. Needs the in-process
// dispatch registry.
func requireNoSiblingDispatch(_ context.Context, conversation, operation seam.OpaqueID) error {
	return fmt.Errorf("conversation: join needed: in-process dispatch registry cannot yet tell whether another operation owns conversation %s (retiring %s)", conversation, operation)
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

// removeInboxWorkingTurn must delete the unconsumed tool-round working turn
// (operation, sequence) that an inbox item prepared. Needs the working-turn
// owner's in-process store.
func removeInboxWorkingTurn(_ context.Context, operation seam.OpaqueID, sequence uint64) error {
	return fmt.Errorf("conversation: join needed: working-turn store cannot yet remove sequence %d of operation %s", sequence, operation)
}
