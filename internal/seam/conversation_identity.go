package seam

import "context"

// ReadConversationIdentity is a conversation's current head, generation and
// standing owner, read without loading its messages. Callers that only need
// who owns a conversation and where its head is (a send's ownership check, a
// recovery action, the composer's permission tier, a rollover request) use it
// instead of LoadTranscript, which reads and decodes every message of a
// conversation that can be tens of megabytes.
//
// The conversation store answers from its saved summary of the transcript
// when it can (ConversationCoordinateReader). A store that cannot read a
// coordinate alone is asked for its transcript and the same fields are
// taken from it.
func ReadConversationIdentity(ctx context.Context, store MessageStore, id OpaqueID) (Conversation, error) {
	if reader, ok := store.(ConversationCoordinateReader); ok {
		coordinate, err := reader.ReadConversationCoordinate(ctx, id)
		if err != nil {
			return Conversation{}, err
		}
		return Conversation{ConversationID: coordinate.ConversationID, HeadID: coordinate.HeadID,
			Generation: coordinate.Generation, StandingAgentID: coordinate.StandingAgentID}, nil
	}
	transcript, err := store.LoadTranscript(ctx, id)
	if err != nil {
		return Conversation{}, err
	}
	return transcript.Conversation, nil
}
