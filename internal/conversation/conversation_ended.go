package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// SetConversationEndObserver installs the one reader told that a conversation
// was archived or deleted, by a person, an agent or the storage sweep. It is
// told once the transcript has moved or gone, so after any reply that was
// writing into the conversation. It runs under the store's locks: it must not
// block or call back into the store.
func (s *Store) SetConversationEndObserver(observe func(seam.OpaqueID)) {
	s.endObserver.Store(&observe)
}

func (s *Store) conversationEnded(id seam.OpaqueID) {
	if observe := s.endObserver.Load(); observe != nil && *observe != nil {
		(*observe)(id)
	}
}
