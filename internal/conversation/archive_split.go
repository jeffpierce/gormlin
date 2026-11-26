package conversation

import (
	"fmt"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// refuseSplitArchive protects restore and delete from exposing a second archived transcript when
// they remove the first. The month mover can resolve a split only after verifying both copies match.
func refuseSplitArchive(root, id string, monthDelete bool) error {
	name := transcriptFileName(id)
	month := indexedArchiveDir(root, name)
	if month == root {
		return nil
	}
	plain, gz, err := archivedForms(filepath.Join(root, name))
	if err != nil {
		return fmt.Errorf("check flat archive for a second copy: %w", err)
	}
	if !plain && !gz {
		return nil
	}
	plain, gz, err = archivedForms(filepath.Join(month, name))
	if err != nil {
		return fmt.Errorf("check month archive for a second copy: %w", err)
	}
	if !plain && !gz {
		return nil
	}
	message := "This conversation has archived copies in two folders. Wait for archive migration to finish. If both copies remain, move one outside the archive and try again."
	if monthDelete {
		return archiveConversationKept(message)
	}
	return catalogError(seam.CodeConversationBusy, "archive_copies_in_two_folders", message)
}
