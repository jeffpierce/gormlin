// conversation_placement.go answers "does this conversation still exist, and where" from the transcript files'
// metadata alone. A retained record (a Jobs run's parent) may name a conversation the operator has since
// archived, and the presence check runs once a minute per such result: it must not parse a transcript that can
// be tens of megabytes when the only answer kept is whether the file is there.

package conversation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ConversationPlacement is where a conversation's transcript lies: among the active transcripts, in the
// archive (its month folder or the flat one, plain or compressed), or nowhere (deleted).
type ConversationPlacement string

const (
	ConversationPlacementActive   ConversationPlacement = "active"
	ConversationPlacementArchived ConversationPlacement = "archived"
	ConversationPlacementMissing  ConversationPlacement = "missing"
)

// PlaceConversation reports where conversationID's transcript lies, using file metadata only: it stats the
// active file and looks for the archived form, and never opens or decodes a transcript. A conversation with no
// file in either home is ConversationPlacementMissing; a file or folder that cannot be read is returned as its
// own error, so a disk failure is never reported as a deleted conversation.
func (s *Store) PlaceConversation(ctx context.Context, id seam.OpaqueID) (ConversationPlacement, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	files, _, err := transcriptFilesForAuthority(ctx, s.homes)
	if err != nil {
		return "", err
	}
	active, _, err := files.path(string(id))
	if err != nil {
		return "", err
	}
	// Unarchive installs the active file before removing the archive. Seeing
	// opposite sides of that move would permanently dismiss a pending result.
	defer files.lockConv(string(id), "placement")()
	if found, err := transcriptPresent(active); err != nil {
		return "", fmt.Errorf("conversation: read the active transcript of %s: %w", id, err)
	} else if found {
		return ConversationPlacementActive, nil
	}
	archived, err := files.archivePath(string(id))
	if err != nil {
		return "", err
	}
	if found, err := transcriptPresent(archived); err != nil {
		return "", fmt.Errorf("conversation: read the archived transcript of %s: %w", id, err)
	} else if found {
		return ConversationPlacementArchived, nil
	}
	found, err := files.archivedInAnyFolder(transcriptFileName(string(id)))
	if err != nil {
		return "", err
	} else if found {
		return ConversationPlacementArchived, nil
	}
	return ConversationPlacementMissing, nil
}

// archivedInAnyFolder reports whether name exists in the flat archive or in any of its month folders. It is the
// fallback for a transcript whose month the in-process index has not heard of, and it lists folders rather than
// trusting a listing that failed: a folder that cannot be read is returned, never taken for an empty one.
func (f *TranscriptFiles) archivedInAnyFolder(name string) (bool, error) {
	root := f.archiveRoot()
	dirs := []string{root}
	entries, err := os.ReadDir(root)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("conversation: list the transcript archive: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() && jobfiles.IsArchiveMonth(entry.Name()) {
			dirs = append(dirs, filepath.Join(root, entry.Name()))
		}
	}
	for _, dir := range dirs {
		if found, err := transcriptPresent(filepath.Join(dir, name)); err != nil {
			return false, fmt.Errorf("conversation: read the transcript archive folder %s: %w", dir, err)
		} else if found {
			return true, nil
		}
	}
	return false, nil
}

// transcriptPresent reports whether the transcript at path, or its compressed form, exists. A stat that fails
// for any reason but absence is returned, so an unreadable folder is never mistaken for a deleted chat.
func transcriptPresent(path string) (bool, error) {
	plain, gz, err := archivedForms(path)
	return plain || gz, err
}
