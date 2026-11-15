package conversation

import (
	"errors"
	"fmt"
	"os"
)

// Select one retained home while holding the same owner lock as placement
// changes. Reads stream outside that lock, then revalidate the open file.
func openWorkReplaySnapshot(files *TranscriptFiles, conversation string) (*os.File, string, string, os.FileInfo, uint64, error) {
	files.mu.Lock()
	needsRecovery := files.uncertain[conversation]
	files.mu.Unlock()
	if needsRecovery {
		finish := beginTranscriptMutation(files)
		defer finish()
	}
	files.mu.Lock()
	if files.uncertain[conversation] && !needsRecovery {
		files.mu.Unlock()
		return nil, "", "", nil, 0, fmt.Errorf("work replay: transcript became uncertain before inspection")
	}
	path, id, err := workReplayPlacement(files, conversation)
	if err != nil {
		files.mu.Unlock()
		return nil, "", "", nil, 0, err
	}
	epoch := files.uncertainEpoch[conversation]
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		files.mu.Unlock()
		return nil, "", "", nil, 0, err
	}
	info, err := file.Stat()
	files.mu.Unlock()
	if err != nil {
		_ = file.Close()
		return nil, "", "", nil, 0, err
	}
	// Sync can block on disk. No shared transcript or lifecycle mutex spans it.
	if err = file.Sync(); err != nil {
		_ = file.Close()
		return nil, "", "", nil, 0, fmt.Errorf("work replay: sync retained transcript: %w", err)
	}
	files.mu.Lock()
	err = verifyWorkReplaySnapshotLocked(files, conversation, path, file, info, epoch)
	if err == nil && needsRecovery {
		delete(files.uncertain, conversation)
		delete(files.open, conversation)
	}
	files.mu.Unlock()
	if err != nil {
		_ = file.Close()
		return nil, "", "", nil, 0, err
	}
	return file, path, id, info, epoch, nil
}

// Caller holds files.mu; both homes or neither are never proof of absence.
func workReplayPlacement(files *TranscriptFiles, conversation string) (string, string, error) {
	active, id, err := files.path(conversation)
	if err != nil {
		return "", "", err
	}
	archived, err := files.archivePath(conversation)
	if err != nil {
		return "", "", err
	}
	_, activeErr := os.Stat(active)
	_, archiveErr := os.Stat(archived)
	if activeErr != nil && !errors.Is(activeErr, os.ErrNotExist) {
		return "", "", activeErr
	}
	if archiveErr != nil && !errors.Is(archiveErr, os.ErrNotExist) {
		return "", "", archiveErr
	}
	if (activeErr == nil) == (archiveErr == nil) {
		return "", "", fmt.Errorf("work replay: transcript placement is missing or ambiguous")
	}
	if activeErr == nil {
		return active, id, nil
	}
	return archived, id, nil
}

func verifyWorkReplaySnapshot(files *TranscriptFiles, conversation, priorPath string, file *os.File, prior os.FileInfo, epoch uint64) error {
	files.mu.Lock()
	defer files.mu.Unlock()
	return verifyWorkReplaySnapshotLocked(files, conversation, priorPath, file, prior, epoch)
}

func verifyWorkReplaySnapshotLocked(files *TranscriptFiles, conversation, priorPath string, file *os.File, prior os.FileInfo, epoch uint64) error {
	if files.uncertainEpoch[conversation] != epoch {
		return fmt.Errorf("work replay: transcript write is uncertain")
	}
	path, _, err := workReplayPlacement(files, conversation)
	if err != nil || path != priorPath {
		return fmt.Errorf("work replay: transcript placement changed: %v", err)
	}
	current, err := os.Stat(path)
	if err != nil {
		return err
	}
	openInfo, err := file.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(prior, current) || !os.SameFile(prior, openInfo) || current.Size() != prior.Size() || openInfo.Size() != prior.Size() {
		return fmt.Errorf("work replay: retained transcript changed during inspection")
	}
	return nil
}
