package jobfiles

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// ConfirmActiveReplacement syncs and verifies the exact prepared replacement.
// A mismatch is unknown, not evidence that a previous write had no effect.
// The caller must retain its owner fence through confirmation and publication.
// A pin is shared by wrappers of the same live in-process authority; it does
// not cover external writers or unproven aliases. This has the same file-sync
// guarantee as WriteJSON, not a stronger power-loss guarantee.
func (s *Store) ConfirmActiveReplacement(ctx context.Context, attempted Job) (confirmed bool, err error) {
	return s.confirmRetainedReplacement(ctx, attempted, false)
}

// ConfirmRetainedReplacement syncs the same frozen attempt at its explicit
// active or archived home. The caller must retain its original pin through
// confirmation and the short final projection guard.
func (s *Store) ConfirmRetainedReplacement(ctx context.Context, attempted Job, archived bool) (confirmed bool, err error) {
	return s.confirmRetainedReplacement(ctx, attempted, archived)
}

func (s *Store) confirmRetainedReplacement(ctx context.Context, attempted Job, archived bool) (confirmed bool, err error) {
	if attempted.ID == "" || attempted.Kind == "" || attempted.State == "" || attempted.UpdatedAt.IsZero() {
		return false, fmt.Errorf("job replacement attempt identity is incomplete")
	}
	finish, err := s.BeginOwnerOperation(ctx, attempted.ID)
	if err != nil {
		return false, err
	}
	defer finish()
	// Registered before the lock so it runs after the unlock: a log handler may list jobs.
	reconciled := false
	defer func() {
		if reconciled {
			s.log.Debug("jobs index entry reconciled", "module", "jobs", "job_id", attempted.ID, "state", attempted.State, "archived", archived,
				"effect", "only this entry was updated in the index and the active set; no rebuild")
		}
	}()
	s.mu.Lock()
	home, err := s.uniqueLocked(attempted.ID, ".json")
	wantedHome := Folder
	if archived {
		wantedHome = ArchiveFolder
	}
	if err != nil || home != wantedHome {
		s.mu.Unlock()
		if err != nil {
			return false, err
		}
		return false, fmt.Errorf("job %s replacement placement is unavailable", attempted.ID)
	}
	name, err := s.files.Path(wantedHome + "/" + attempted.ID + ".json")
	if err != nil {
		s.mu.Unlock()
		return false, err
	}
	file, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		s.mu.Unlock()
		return false, err
	}
	info, err := file.Stat()
	s.mu.Unlock()
	defer func() {
		if closeErr := file.Close(); closeErr != nil && err == nil {
			confirmed, err = false, closeErr
		}
	}()
	if err != nil {
		return false, err
	}
	if err = ctx.Err(); err != nil {
		return false, err
	}
	if err = file.Sync(); err != nil {
		return false, fmt.Errorf("job %s replacement sync: %w", attempted.ID, err)
	}
	data, err := io.ReadAll(io.LimitReader(file, filestore.MaxFileBytes+1))
	if err != nil || len(data) > filestore.MaxFileBytes {
		return false, fmt.Errorf("job %s replacement read is unavailable: %v", attempted.ID, err)
	}
	var observed Job
	if err = json.Unmarshal(data, &observed); err != nil {
		return false, fmt.Errorf("job %s replacement is unreadable: %w", attempted.ID, err)
	}
	want, wantErr := json.Marshal(attempted)
	got, gotErr := json.Marshal(observed)
	if wantErr != nil || gotErr != nil || !bytes.Equal(want, got) {
		return false, fmt.Errorf("job %s replacement differs from the retained attempt", attempted.ID)
	}
	if err = ctx.Err(); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	home, err = s.uniqueLocked(attempted.ID, ".json")
	if err != nil || home != wantedHome {
		return false, fmt.Errorf("job %s replacement placement changed: %v", attempted.ID, err)
	}
	current, err := os.Stat(name)
	if err != nil {
		return false, err
	}
	opened, err := file.Stat()
	if err != nil {
		return false, err
	}
	if !os.SameFile(info, current) || !os.SameFile(info, opened) || info.Size() != current.Size() || info.Size() != opened.Size() || !info.ModTime().Equal(current.ModTime()) || !info.ModTime().Equal(opened.ModTime()) {
		return false, fmt.Errorf("job %s replacement changed while syncing", attempted.ID)
	}
	// The bytes on disk equal the attempt (checked above), so this one id is
	// settled in place; every other entry of the index is untouched.
	if archived {
		s.indexRemoveLocked(attempted.ID, attempted.Kind)
	} else {
		s.indexPutLocked(attempted)
	}
	reconciled = true
	return true, nil
}
