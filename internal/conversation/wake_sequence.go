package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const wakeSequenceFact = "wake_visibility_sequence_v1"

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
	// No caller can publish this sequence until allocation returns. If an
	// allocator or notification panics, abandon this reservation while keeping
	// any already allocated number consumed, and preserve the original panic.
	defer func() {
		if recovered := recover(); recovered != nil {
			func() {
				defer func() { _ = recover() }()
				finish()
			}()
			panic(recovered)
		}
	}()
	sequence, err := s.nextWakeVisibilitySequence(ctx, conversation)
	if err != nil {
		finish()
		return 0, nil, err
	}
	return sequence, finish, nil
}

// nextWakeVisibilitySequence persists each allocation before it can be used.
// Gaps from failed preparation are harmless. All wake producers share this
// allocator, and archived transcripts participate when the host starts.
func (s *Store) nextWakeVisibilitySequence(ctx context.Context, conversation seam.OpaqueID) (int64, error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return 0, err
	}
	f := s.flight()
	f.wakeSequenceMu.Lock()
	defer f.wakeSequenceMu.Unlock()
	return s.nextWakeVisibilitySequenceLocked(ctx, files, f, conversation)
}

// f.wakeSequenceMu is held. No flight lock is held during transcript I/O.
func (s *Store) nextWakeVisibilitySequenceLocked(ctx context.Context, files *TranscriptFiles, f *flightMemory, conversation seam.OpaqueID) (int64, error) {
	if f.wakeSequenceRoots == nil {
		f.wakeSequenceRoots = make(map[string]bool)
	}
	if !f.wakeSequenceRoots[files.root] {
		archive, err := files.archiveView()
		if err != nil {
			return 0, err
		}
		// Each transcript's summary holds its last wake sequence fact, so the
		// first allocation opens no transcript.
		for _, source := range []*TranscriptFiles{files, archive} {
			entries, err := source.summaries(ctx)
			if err != nil {
				return 0, err
			}
			for _, entry := range entries {
				if entry.sum.Unreadable != "" {
					return 0, errors.New(entry.sum.Unreadable)
				}
				if len(entry.sum.Wake) == 0 {
					continue
				}
				var last struct {
					Sequence int64 `json:"sequence"`
				}
				if err := json.Unmarshal(entry.sum.Wake, &last); err != nil {
					return 0, fmt.Errorf("decode conversation fact %q for %s: %w", wakeSequenceFact, entry.id, err)
				}
				if last.Sequence > f.wakeSeq {
					f.wakeSeq = last.Sequence
				}
			}
		}
		f.wakeSequenceRoots[files.root] = true
	}
	if f.wakeSeq == math.MaxInt64 {
		return 0, fmt.Errorf("wake visibility sequence exhausted")
	}
	next := f.wakeSeq + 1
	// A write error may mean the fact reached disk despite an uncertain Sync.
	// Never reuse its number in this process even when the write reports failure.
	f.wakeSeq = next
	if err := files.AppendFact(ctx, string(conversation), wakeSequenceFact, struct {
		Sequence int64 `json:"sequence"`
	}{next}); err != nil {
		return 0, err
	}
	return next, nil
}
