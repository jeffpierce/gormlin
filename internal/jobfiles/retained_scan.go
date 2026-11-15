package jobfiles

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RetainedStamp identifies an envelope and placement snapshot mediated by the
// same live in-process root authority, including its other Store wrappers.
// It does not detect unmediated external writes or unproven path aliases.
type RetainedStamp struct {
	Epoch    string
	Revision uint64
}

var ErrRetainedChanged = errors.New("retained jobs changed during discovery; refresh the list")

type RetainedProblem string

const (
	RetainedInvalidIdentity RetainedProblem = "invalid_identity"
	RetainedAmbiguous       RetainedProblem = "ambiguous_placement"
	RetainedUnreadable      RetainedProblem = "unreadable"
	RetainedInvalidEnvelope RetainedProblem = "invalid_envelope"
)

// RetainedEntry names one physical entry; ID is empty if its name is invalid.
// Problem and Err are populated instead of Job when the item cannot be read.
type RetainedEntry struct {
	ID       string
	Archived bool
	Job      Job
	Problem  RetainedProblem
	Err      error
}

func (s *Store) noteRetainedChangeLocked() {
	if s.retainedRevision == ^uint64(0) {
		s.retainedEpoch = string(seam.NewOpaqueID())
		s.retainedRevision = 0
	}
	s.retainedRevision++
}

func (s *Store) RetainedStamp() RetainedStamp {
	finish, err := s.beginUse()
	if err != nil {
		return RetainedStamp{}
	}
	defer finish()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.retainedEpoch == "" {
		s.retainedEpoch = string(seam.NewOpaqueID())
	}
	return RetainedStamp{Epoch: s.retainedEpoch, Revision: s.retainedRevision}
}

// ScanRetained streams both homes without holding the placement lock across
// visit. It validates each physical filename and reports unreadable,
// conflicting, or malformed entries rather than silently skipping them.
// Callers must not publish visited data until this function succeeds, and
// must recheck RetainedStamp after any subsequent work before publication.
// Work is proportional to the full retained inventory; memory is bounded by
// one envelope and a small directory batch, excluding data retained by visit.
func (s *Store) ScanRetained(ctx context.Context, visit func(RetainedEntry) error) (RetainedStamp, error) {
	if ctx == nil || visit == nil {
		return RetainedStamp{}, errors.New("retained scan requires a context and visitor")
	}
	finish, err := s.beginUse()
	if err != nil {
		return RetainedStamp{}, err
	}
	defer finish()
	s.mu.Lock()
	uncertain := len(s.uncertainWrites) != 0
	s.mu.Unlock()
	if uncertain {
		return RetainedStamp{}, ErrWriteUnconfirmed
	}
	start := s.RetainedStamp()
	for _, folder := range []string{Folder, ArchiveFolder} {
		if err := s.scanRetainedFolder(ctx, folder, visit); err != nil {
			return start, err
		}
	}
	if err := ctx.Err(); err != nil {
		return start, err
	}
	s.mu.Lock()
	changed := s.retainedEpoch != start.Epoch || s.retainedRevision != start.Revision
	uncertain = len(s.uncertainWrites) != 0
	s.mu.Unlock()
	if uncertain {
		return start, ErrWriteUnconfirmed
	}
	if changed {
		return start, ErrRetainedChanged
	}
	return start, nil
}

func (s *Store) scanRetainedFolder(ctx context.Context, folder string, visit func(RetainedEntry) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	name, err := s.files.Path(folder)
	if err != nil {
		return err
	}
	dir, err := os.Open(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open retained jobs inventory: %w", err)
	}
	defer dir.Close()
	for {
		entries, readErr := dir.ReadDir(64)
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			name := entry.Name()
			if !strings.HasSuffix(name, ".json") {
				if strings.HasSuffix(strings.ToLower(name), ".json") {
					if err := visit(RetainedEntry{Archived: folder == ArchiveFolder, Problem: RetainedInvalidIdentity, Err: errors.New("retained job filename is not canonical")}); err != nil {
						return err
					}
				}
				continue
			}
			id := strings.TrimSuffix(name, ".json")
			if !validID.MatchString(id) || entry.IsDir() {
				if err := visit(RetainedEntry{Archived: folder == ArchiveFolder, Problem: RetainedInvalidIdentity, Err: errors.New("retained job filename is invalid")}); err != nil {
					return err
				}
				continue
			}
			item, err := s.readRetainedEntry(id, folder)
			if err != nil {
				return err
			}
			if err = visit(item); err != nil {
				return err
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return fmt.Errorf("read retained jobs inventory: %w", readErr)
		}
	}
}

func (s *Store) readRetainedEntry(id, folder string) (RetainedEntry, error) {
	item := RetainedEntry{ID: id, Archived: folder == ArchiveFolder}
	s.mu.Lock()
	defer s.mu.Unlock()
	active, err := s.exists(Folder + "/" + id + ".json")
	if err != nil {
		return item, fmt.Errorf("inspect retained job placement: %w", err)
	}
	archived, err := s.exists(ArchiveFolder + "/" + id + ".json")
	if err != nil {
		return item, fmt.Errorf("inspect retained job placement: %w", err)
	}
	if active && archived {
		item.Problem, item.Err = RetainedAmbiguous, errors.New("retained job exists in both homes")
		return item, nil
	}
	if (folder == Folder && !active) || (folder == ArchiveFolder && !archived) {
		return item, ErrRetainedChanged
	}
	if err = s.files.ReadJSON(folder+"/"+id+".json", &item.Job); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return item, ErrRetainedChanged
		}
		item.Job, item.Problem, item.Err = Job{}, RetainedUnreadable, fmt.Errorf("retained job cannot be read: %w", err)
		return item, nil
	}
	if item.Job.ID != id || item.Job.Kind == "" || item.Job.State == "" {
		item.Job, item.Problem, item.Err = Job{}, RetainedInvalidEnvelope, errors.New("retained job envelope has invalid identity or state")
	}
	return item, nil
}
