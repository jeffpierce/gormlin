package conversation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
)

// workReplayOpens counts transcript files opened to read retained history,
// so the cost of a read can be observed as a number of files, not guessed.
var workReplayOpens atomic.Int64

// Select one retained home while holding the same owner lock as placement
// changes. Reads stream outside that lock, then revalidate the open file.
// Under a pinned history the pinned length bounds the read instead.
func openWorkReplaySnapshot(ctx context.Context, files *TranscriptFiles, conversation string) (*os.File, string, string, os.FileInfo, uint64, error) {
	if holder := workReplayPinFor(ctx, files); holder != nil {
		pin, err := holder.get()
		if err != nil {
			return nil, "", "", nil, 0, err
		}
		return pin.open(files, conversation)
	}
	needsRecovery := files.isUncertain(conversation)
	if needsRecovery {
		finish := beginTranscriptMutation(files)
		defer finish()
	}
	unlock := files.lockConv(conversation, "work_replay_open")
	if files.isUncertain(conversation) && !needsRecovery {
		unlock()
		return nil, "", "", nil, 0, fmt.Errorf("work replay: transcript became uncertain before inspection")
	}
	path, id, err := workReplayPlacement(files, conversation)
	if err != nil {
		unlock()
		return nil, "", "", nil, 0, err
	}
	epoch := files.uncertainEpochOf(conversation)
	workReplayOpens.Add(1)
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		unlock()
		return nil, "", "", nil, 0, err
	}
	info, err := file.Stat()
	unlock()
	if err != nil {
		_ = file.Close()
		return nil, "", "", nil, 0, err
	}
	// Sync can block on disk. No shared transcript or lifecycle mutex spans it.
	if err = file.Sync(); err != nil {
		_ = file.Close()
		return nil, "", "", nil, 0, fmt.Errorf("work replay: sync retained transcript: %w", err)
	}
	unlock = files.lockConv(conversation, "work_replay_verify")
	err = verifyWorkReplaySnapshotLocked(files, conversation, path, file, info, epoch, false)
	if err == nil && needsRecovery {
		files.clearUncertain(conversation)
		files.dropOpen(conversation)
	}
	unlock()
	if err != nil {
		_ = file.Close()
		return nil, "", "", nil, 0, err
	}
	return file, path, id, info, epoch, nil
}

// Caller holds the conversation's state lock; both homes or neither are never proof of absence.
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

func verifyWorkReplaySnapshot(ctx context.Context, files *TranscriptFiles, conversation, priorPath string, file *os.File, prior os.FileInfo, epoch uint64) error {
	pinned := workReplayPinFor(ctx, files) != nil
	defer files.lockConv(conversation, "work_replay_verify")()
	return verifyWorkReplaySnapshotLocked(files, conversation, priorPath, file, prior, epoch, pinned)
}

// verifyWorkReplaySnapshotLocked requires the same file, placement and write
// certainty the read began with. An unpinned read also requires the same
// length; a pinned read requires at least the pinned length, because it never
// reads past it and transcripts only grow by appended lines.
func verifyWorkReplaySnapshotLocked(files *TranscriptFiles, conversation, priorPath string, file *os.File, prior os.FileInfo, epoch uint64, pinned bool) error {
	if files.uncertainEpochOf(conversation) != epoch {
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
	if !os.SameFile(prior, current) || !os.SameFile(prior, openInfo) {
		return fmt.Errorf("work replay: retained transcript changed during inspection")
	}
	shorter := current.Size() < prior.Size() || openInfo.Size() < prior.Size()
	if shorter || (!pinned && (current.Size() != prior.Size() || openInfo.Size() != prior.Size())) {
		return fmt.Errorf("work replay: retained transcript changed during inspection")
	}
	return nil
}
