package conversation

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A successor can need boot settlement after its predecessor was archived.
// Read that retained choice from the archive without writing to that view.
func copyRolloverModelChoice(ctx context.Context, files *TranscriptFiles, parent, child seam.OpaqueID) (*copiedModelChoice, error) {
	path, _, err := files.path(string(parent))
	if err != nil {
		return nil, err
	}
	_, err = os.Stat(path)
	if err == nil {
		return copyModelChoice(ctx, parent, child)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	archivePath, err := files.archivePath(string(parent))
	if err != nil {
		return nil, err
	}
	if _, err = statTranscript(archivePath); err != nil {
		return nil, fmt.Errorf("rollover predecessor %s choice unavailable: %w", parent, err)
	}
	archive, err := files.archiveView()
	if err != nil {
		return nil, err
	}
	var fact modelChoiceFact
	found, err := archive.ReadFact(ctx, string(parent), modelChoiceFactName, &fact)
	if err != nil || !found {
		return nil, err
	}
	release, err := acquireChoiceTransaction(ctx, child)
	if err != nil {
		return nil, err
	}
	defer release()
	if _, exists, err := loadConversationChoiceLocked(ctx, child); err != nil {
		return nil, err
	} else if exists {
		return nil, nil
	}
	choice := liveModelChoice{route: fact.Route, effort: fact.Effort, window: fact.Window, revision: fact.Revision}
	if err := storeConversationChoiceLocked(ctx, child, choice); err != nil {
		return nil, err
	}
	return &copiedModelChoice{revision: choice.revision}, nil
}
