package conversation

import "context"

// JournalFootprint reports the in-process journal.
type JournalFootprint struct {
	Frames int64 `json:"frames"`
}

func (s *Store) ReadJournalFootprint(context.Context) (JournalFootprint, error) {
	return JournalFootprint{Frames: frameCount()}, nil
}
