package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// JournalFootprint reports the in-process journal.
type JournalFootprint struct {
	Frames int64 `json:"frames"`
}

// JournalStats is what the in-process journal and the running turns hold, for
// the runtime receipt. FrameSlots is the room kept for frames: well over Frames
// means the lists are holding on to memory for frames already released.
type JournalStats struct {
	Frames, StreamFrames, FrameSlots int
	PayloadBytes, StreamBytes        int64
	WorkingOperations, WorkingTurns  int // operations whose working turns still carry content
}

func ReadJournalStats() JournalStats {
	var out JournalStats
	frameStore.mu.Lock()
	for _, list := range frameStore.byID {
		out.Frames += len(list)
		out.FrameSlots += cap(list)
		for _, f := range list {
			out.PayloadBytes += int64(len(f.Payload))
			if f.SchemaVersion == seam.SchemaStreamEvent {
				out.StreamFrames++
				out.StreamBytes += int64(len(f.Payload))
			}
		}
	}
	frameStore.mu.Unlock()
	work.mu.Lock()
	for _, turns := range work.turns {
		if len(turns) > 0 && !turns[0].released {
			out.WorkingOperations++
			out.WorkingTurns += len(turns)
		}
	}
	work.mu.Unlock()
	return out
}

func (s *Store) ReadJournalFootprint(context.Context) (JournalFootprint, error) {
	return JournalFootprint{Frames: frameCount()}, nil
}
