package conversation

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// reserveWakeVisibility fences cursor snapshots until this sequence is either
// published into the destination's queue or abandoned. The completion must be
// called without f.mu held, including on every error after reservation.
func (s *Store) reserveWakeVisibility(ctx context.Context, conversation seam.OpaqueID) (int64, func(), error) {
	f := s.flight()
	f.mu.Lock()
	if f.wakeVisibilityPending == nil {
		f.wakeVisibilityPending = make(map[seam.OpaqueID]int)
	}
	f.wakeVisibilityPending[conversation]++
	f.mu.Unlock()
	var once sync.Once
	finish := func() {
		notify := false
		once.Do(func() {
			f.mu.Lock()
			f.wakeVisibilityPending[conversation]--
			notify = f.wakeVisibilityPending[conversation] == 0
			if notify {
				delete(f.wakeVisibilityPending, conversation)
			}
			f.mu.Unlock()
		})
		if notify {
			notifyStateContext(ctx, seam.StateTopicConversationInbox, string(conversation), 0)
			notifyStateContext(ctx, seam.StateTopicGlobalWork, seam.StateScopeGlobal, 0)
		}
	}
	sequence, err := s.nextWakeVisibilitySequence(ctx)
	if err != nil {
		finish()
		return 0, nil, err
	}
	return sequence, finish, nil
}

// Wake cursors order the live queue. Use the inbox clock and advance under
// the allocator lock even when the clock repeats. No other conversation
// needs reading and allocating a number never appends to a transcript.
func (s *Store) nextWakeVisibilitySequence(ctx context.Context) (int64, error) {
	f := s.flight()
	f.wakeSequenceMu.Lock()
	defer f.wakeSequenceMu.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if f.wakeSeq == math.MaxInt64 {
		return 0, fmt.Errorf("wake visibility sequence exhausted")
	}
	f.wakeSeq = max(f.wakeSeq+1, time.Now().UnixMicro())
	return f.wakeSeq, nil
}
