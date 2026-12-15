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
	if _, err := os.Stat(active); err == nil {
		return files, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("locate active transcript %s: %w", id, err)
	}
	archive, err := files.archivePath(string(id))
	if err != nil {
		return nil, err
	}
	plain, gz, err := archivedForms(archive)
	if err != nil {
		return nil, fmt.Errorf("locate archived transcript %s: %w", id, err)
	}
	if !plain && !gz {
		return nil, &NotFoundError{ConversationID: string(id)}
	}
	return files.archiveView()
}
