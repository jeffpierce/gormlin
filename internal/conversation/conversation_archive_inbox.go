package conversation

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// archiveTranscriptView finds the exact retained transcript in either home.
func (s *Store) archiveTranscriptView(id seam.OpaqueID) (*TranscriptFiles, error) {
	files, err := s.archiveFiles()
	if err != nil {
		return nil, err
	}
	active, _, err := files.path(string(id))
	if err != nil {
		return nil, err
	}
	archive, err := files.archivePath(string(id))
	if err != nil {
		return nil, err
	}
	_, activeErr := os.Stat(active)
	_, archiveErr := os.Stat(archive)
	if activeErr != nil && !errors.Is(activeErr, os.ErrNotExist) {
		return nil, fmt.Errorf("locate active transcript %s: %w", id, activeErr)
	}
	if archiveErr != nil && !errors.Is(archiveErr, os.ErrNotExist) {
		return nil, fmt.Errorf("locate archived transcript %s: %w", id, archiveErr)
	}
	if activeErr == nil && archiveErr == nil {
		return nil, fmt.Errorf("conversation %s has transcripts in both active and archive homes", id)
	}
	if activeErr != nil && archiveErr != nil {
		return nil, fmt.Errorf("conversation %s transcript is unavailable in both homes", id)
	}
	if activeErr != nil {
		files, err = files.archiveView()
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

// archiveUnclaimedInbox inspects retained queue facts even after a host restart.
func (s *Store) archiveUnclaimedInbox(ctx context.Context, id seam.OpaqueID) (bool, error) {
	files, err := s.archiveTranscriptView(id)
	if err != nil {
		return false, err
	}
	items, err := files.unclaimedInConversation(ctx, string(id))
	if err != nil {
		return false, fmt.Errorf("read retained inbox: %w", err)
	}
	return len(items) != 0, nil
}
