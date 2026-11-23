package conversation

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// archiveFolder is transcripts/archive/. ConversationIDs skips folders, so a
// transcript moved here leaves the catalog without any other bookkeeping.
const archiveFolder = "archive"

func (f *TranscriptFiles) archiveRoot() string { return filepath.Join(f.root, archiveFolder) }

func (f *TranscriptFiles) archivePath(conversationID string) (string, error) {
	path, _, err := f.path(conversationID)
	if err != nil {
		return "", err
	}
	return filepath.Join(f.archiveRoot(), filepath.Base(path)), nil
}

// archiveView is a read-only view of transcripts/archive/, built on demand.
func (f *TranscriptFiles) archiveView() (*TranscriptFiles, error) {
	if err := os.MkdirAll(f.archiveRoot(), 0o700); err != nil {
		return nil, fmt.Errorf("create transcript archive folder: %w", err)
	}
	epochRoot := f.root
	if f.epochRoot != "" {
		epochRoot = f.epochRoot
	}
	return &TranscriptFiles{root: f.archiveRoot(), epochRoot: epochRoot, open: map[string]*transcriptFileState{}, quiet: true}, nil
}

// moveToArchive moves the active transcript into transcripts/archive/ and drops
// its in-process copy under the transcript lock.
func (f *TranscriptFiles) moveToArchive(conversationID string) error {
	finishMutation := beginTranscriptMutation(f)
	defer finishMutation()
	defer f.lockCommit(conversationID, "archive")()
	from, _, err := f.path(conversationID)
	if err != nil {
		return err
	}
	to, err := f.archivePath(conversationID)
	if err != nil {
		return err
	}
	defer f.lockConv(conversationID, "archive")()
	if f.isUncertain(conversationID) {
		if err := syncTranscript(from); err != nil {
			return fmt.Errorf("reconcile transcript before archive: %w", err)
		}
		f.clearUncertain(conversationID)
	}
	if _, statErr := os.Stat(to); statErr == nil {
		return fmt.Errorf("an archived transcript for conversation %s already exists", conversationID)
	}
	if err := os.MkdirAll(f.archiveRoot(), 0o700); err != nil {
		return fmt.Errorf("create transcript archive folder: %w", err)
	}
	if err := os.Rename(from, to); err != nil {
		return fmt.Errorf("archive transcript of conversation %s: %w", conversationID, err)
	}
	f.moveSummary(conversationID, f.root, f.archiveRoot())
	f.notePlacementChange()
	f.dropOpen(conversationID)
	return nil
}

// moveFromArchive puts an archived transcript back among the active ones.
func (f *TranscriptFiles) moveFromArchive(conversationID string) error {
	finishMutation := beginTranscriptMutation(f)
	defer finishMutation()
	defer f.lockCommit(conversationID, "unarchive")()
	to, _, err := f.path(conversationID)
	if err != nil {
		return err
	}
	from, err := f.archivePath(conversationID)
	if err != nil {
		return err
	}
	defer f.lockConv(conversationID, "unarchive")()
	if _, statErr := os.Stat(to); statErr == nil {
		return fmt.Errorf("an active transcript for conversation %s already exists", conversationID)
	}
	if err := os.Rename(from, to); err != nil {
		return fmt.Errorf("unarchive transcript of conversation %s: %w", conversationID, err)
	}
	f.moveSummary(conversationID, f.archiveRoot(), f.root)
	f.notePlacementChange()
	f.dropOpen(conversationID)
	return nil
}

// removeTranscript deletes the conversation's file, active or archived, and
// reports which it was. A conversation with no file is an error.
func (f *TranscriptFiles) removeTranscript(conversationID string) (archived bool, err error) {
	finishMutation := beginTranscriptMutation(f)
	defer finishMutation()
	defer f.lockCommit(conversationID, "delete")()
	active, _, err := f.path(conversationID)
	if err != nil {
		return false, err
	}
	archive, err := f.archivePath(conversationID)
	if err != nil {
		return false, err
	}
	defer f.lockConv(conversationID, "delete")()
	for _, candidate := range []struct {
		path     string
		archived bool
	}{{active, false}, {archive, true}} {
		rmErr := os.Remove(candidate.path)
		if rmErr == nil {
			home := f.root
			if candidate.archived {
				home = f.archiveRoot()
			}
			dropTranscriptSummary(home, conversationID)
			f.notePlacementChange()
			f.dropOpen(conversationID)
			f.clearUncertain(conversationID)
			return candidate.archived, nil
		}
		if !errors.Is(rmErr, os.ErrNotExist) {
			return false, fmt.Errorf("delete transcript of conversation %s: %w", conversationID, rmErr)
		}
	}
	return false, fmt.Errorf("conversation %s has no transcript file to delete", conversationID)
}
