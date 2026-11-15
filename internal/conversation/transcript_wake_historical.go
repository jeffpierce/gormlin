package conversation

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadHistoricalTranscriptWake reads committed wake evidence along the retained
// inbox lineage, including archived transcripts. Missing/unreadable files never
// become an empty cached transcript or proof that no prior effect occurred.
func (s *Store) ReadHistoricalTranscriptWake(ctx context.Context, parent seam.ConversationCoordinate, sourceRef string) (*TranscriptWake, error) {
	if sourceRef == "" {
		return nil, fmt.Errorf("conversation: historical wake source is empty")
	}
	coordinates, err := s.ReadInboxLineageRead(ctx, parent)
	if err != nil {
		return nil, err
	}
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return nil, err
	}
	var found *TranscriptWake
	for _, coordinate := range coordinates {
		wake, err := files.historicalWake(ctx, string(coordinate.ConversationID), sourceRef)
		if err != nil {
			return nil, err
		}
		if wake == nil {
			continue
		}
		if found != nil && (found.WorkOriginID != wake.WorkOriginID || found.OperationID != wake.OperationID) {
			return nil, fmt.Errorf("conversation: historical wake source has conflicting committed identities")
		}
		found = wake
	}
	return found, nil
}

func (f *TranscriptFiles) historicalWake(ctx context.Context, id, source string) (*TranscriptWake, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Archive, restore, deletion and transcript commits use these same owners.
	// Read fresh bytes rather than accepting an active-folder empty cache.
	f.commitMu.Lock()
	defer f.commitMu.Unlock()
	f.mu.Lock()
	defer f.mu.Unlock()
	path, transcript, err := f.path(id)
	if err != nil {
		return nil, err
	}
	if f.uncertain[id] {
		if err := syncTranscript(path); err != nil {
			return nil, fmt.Errorf("reconcile historical wake transcript: %w", err)
		}
		delete(f.uncertain, id)
		delete(f.open, id)
	}
	state, err := readTranscriptFile(path, id, transcript, true)
	if errors.Is(err, os.ErrNotExist) {
		archived, pathErr := f.archivePath(id)
		if pathErr != nil {
			return nil, pathErr
		}
		state, err = readTranscriptFile(archived, id, transcript, true)
	}
	if err != nil {
		return nil, fmt.Errorf("historical wake evidence unavailable for %q: %w", id, err)
	}
	// Reuse the canonical committed projection without changing its semantics.
	view := &TranscriptFiles{root: f.root, open: map[string]*transcriptFileState{id: state}, quiet: true}
	return view.wakeBySourceRef(ctx, id, source)
}
