package conversation

import (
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
	plain, gz, archiveErr := archivedForms(archive)
	if activeErr != nil && !errors.Is(activeErr, os.ErrNotExist) {
		return nil, fmt.Errorf("locate active transcript %s: %w", id, activeErr)
	}
	if archiveErr != nil {
		return nil, fmt.Errorf("locate archived transcript %s: %w", id, archiveErr)
	}
	archived := plain || gz
	if activeErr == nil && gz && !plain {
		// A compressed copy left beside the active transcript by an interrupted archive or unarchive:
		// the active one is the conversation's.
		return files, nil
	}
	if activeErr == nil && archived {
		return nil, fmt.Errorf("conversation %s has transcripts in both active and archive homes", id)
	}
	if activeErr != nil && !archived {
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
