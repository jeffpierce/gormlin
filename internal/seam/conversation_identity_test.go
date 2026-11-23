package seam

import (
	"context"
	"errors"
	"testing"
)

type identityStoreOnlyTranscript struct {
	MessageStore
	loads int
}

func (s *identityStoreOnlyTranscript) LoadTranscript(_ context.Context, id OpaqueID) (Transcript, error) {
	s.loads++
	return Transcript{Conversation: Conversation{ConversationID: id, HeadID: "head-from-transcript", Generation: 4, StandingAgentID: "owner-t"}}, nil
}

type identityStoreWithReader struct {
	identityStoreOnlyTranscript
	err error
}

func (s *identityStoreWithReader) ReadConversationCoordinate(_ context.Context, id OpaqueID) (ConversationCoordinate, error) {
	return ConversationCoordinate{ConversationID: id, HeadID: "head-from-coordinate", Generation: 9, StandingAgentID: "owner-c"}, s.err
}

func TestReadConversationIdentityUsesTheCoordinateReaderWithoutLoadingTheTranscript(t *testing.T) {
	store := &identityStoreWithReader{}
	got, err := ReadConversationIdentity(context.Background(), store, "c1")
	if err != nil || got != (Conversation{ConversationID: "c1", HeadID: "head-from-coordinate", Generation: 9, StandingAgentID: "owner-c"}) {
		t.Fatalf("identity: %+v %v", got, err)
	}
	if store.loads != 0 {
		t.Fatalf("the transcript was loaded %d times", store.loads)
	}
}

func TestReadConversationIdentityReturnsTheReadersError(t *testing.T) {
	want := errors.New("no head")
	if _, err := ReadConversationIdentity(context.Background(), &identityStoreWithReader{err: want}, "c1"); !errors.Is(err, want) {
		t.Fatalf("error: %v", err)
	}
}

func TestReadConversationIdentityFallsBackToTheTranscriptForAStoreThatCannotReadACoordinate(t *testing.T) {
	store := &identityStoreOnlyTranscript{}
	got, err := ReadConversationIdentity(context.Background(), store, "c2")
	if err != nil || got.HeadID != "head-from-transcript" || got.Generation != 4 || got.StandingAgentID != "owner-t" || store.loads != 1 {
		t.Fatalf("identity: %+v %v loads=%d", got, err, store.loads)
	}
}
