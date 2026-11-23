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
//
// The file is opened read-only and is not synced: reading what this process
// wrote needs no fsync, and a scan of every retained transcript
// (scanRetainedWorkCommand) made one per transcript. The epoch result is always
// 0; it is kept so callers outside this file compile unchanged.
func openWorkReplaySnapshot(ctx context.Context, files *TranscriptFiles, conversation string) (*os.File, string, string, os.FileInfo, uint64, error) {
	if holder := workReplayPinFor(ctx, files); holder != nil {
		pin, err := holder.get()
		if err != nil {
			return nil, "", "", nil, 0, err
		}
		return pin.open(files, conversation)
	}
	unlock := files.lockConv(conversation, "work_replay_open")
	path, id, err := workReplayPlacement(files, conversation)
	if err != nil {
		unlock()
		return nil, "", "", nil, 0, err
	}
	workReplayOpens.Add(1)
	file, err := openReplayFile(path)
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
	return file, path, id, info, 0, nil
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
	if activeErr != nil && !errors.Is(activeErr, os.ErrNotExist) {
		return "", "", activeErr
	}
	plain, gz, archiveErr := archivedForms(archived)
	if archiveErr != nil {
		return "", "", archiveErr
	}
	switch {
	case activeErr == nil && gz && !plain:
		// An interrupted archive or unarchive left a compressed copy beside the active transcript; the
		// active one is the conversation's (transcript_gzip.go shadowedArchiveCopy).
		return active, id, nil
	case (activeErr == nil) == (plain || gz):
		return "", "", fmt.Errorf("work replay: transcript placement is missing or ambiguous")
	case activeErr == nil:
		return active, id, nil
	case plain:
		return archived, id, nil
	}
	return archived + gzSuffix, id, nil
}

// verifyWorkReplaySnapshot requires the same file and placement the read began
// with. The epoch argument is unused (see openWorkReplaySnapshot).
func verifyWorkReplaySnapshot(ctx context.Context, files *TranscriptFiles, conversation, priorPath string, file *os.File, prior os.FileInfo, _ uint64) error {
	defer files.lockConv(conversation, "work_replay_verify")()
	return verifyWorkReplaySnapshotLocked(files, conversation, priorPath, file, prior)
}

// verifyWorkReplaySnapshotLocked requires the same file and placement the read
// began with, and a file no shorter than the length it read to. A read never goes
// past that length and transcripts only grow by appended lines, so growth is not
// a change; a move, replacement or shortening is. Neither an uncertain write nor
// a moved mutation epoch is a reason to refuse: the read uses what is on disk now.
func verifyWorkReplaySnapshotLocked(files *TranscriptFiles, conversation, priorPath string, file *os.File, prior os.FileInfo) error {
	path, _, err := workReplayPlacement(files, conversation)
	if err != nil || path != priorPath {
		return fmt.Errorf("work replay: transcript placement changed: %v", err)
	}
	if isGzipPath(path) {
		// The reader holds an expanded copy of an archived transcript that is never appended to; the
		// placement is what could change, and it has not (work_replay_gzip.go).
		return nil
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
	if current.Size() < prior.Size() || openInfo.Size() < prior.Size() {
		return fmt.Errorf("work replay: retained transcript changed during inspection")
	}
	return nil
}
