package jobfiles

import (
	"context"
	"errors"
	"fmt"
	"os"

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
// ReadSeq names the read of the file that produced the entry: an entry a later
// scan reports with the same nonzero ReadSeq was not read again and has the
// same bytes. Zero means the entry is not kept between scans.
type RetainedEntry struct {
	ID       string
	Archived bool
	Job      Job
	Problem  RetainedProblem
	Err      error
	ReadSeq  uint64
}

// noteRetainedChangeLocked records a write, move or delete of job id: the
// stamp moves and what scans kept for id is dropped.
func (s *Store) noteRetainedChangeLocked(id string) {
	s.asetBeforeMutationLocked() // every envelope mutation passes here before it touches disk
	s.forgetScannedLocked(id)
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

// ScanRetained visits every entry of both homes without holding the placement
// lock across visit. It validates each physical filename and reports
// unreadable, conflicting, or malformed entries rather than silently skipping
// them. Callers must not publish visited data until this function succeeds,
// and must recheck RetainedStamp after any subsequent work before publication.
// Listing is proportional to the retained inventory; an envelope is opened
// only when its file changed since a scan last read it (retained_scan_cache.go).
// Each visited Job owns its Body.
func (s *Store) ScanRetained(ctx context.Context, visit func(RetainedEntry) error) (RetainedStamp, error) {
	stamp, _, err := s.ScanRetainedKind(ctx, "", visit)
	return stamp, err
}

// ScanRetainedKind is ScanRetained for a caller that reads the bodies of one
// kind: every entry is visited, but only entries of kind carry Job.Body (""
// gives every entry its body). It also reports what the scan opened.
func (s *Store) ScanRetainedKind(ctx context.Context, kind string, visit func(RetainedEntry) error) (RetainedStamp, RetainedScanCounts, error) {
	var counts RetainedScanCounts
	if ctx == nil || visit == nil {
		return RetainedStamp{}, counts, errors.New("retained scan requires a context and visitor")
	}
	finish, err := s.beginUse()
	if err != nil {
		return RetainedStamp{}, counts, err
	}
	defer finish()
	s.mu.Lock()
	uncertain := len(s.uncertainWrites) != 0
	s.mu.Unlock()
	if uncertain {
		return RetainedStamp{}, counts, ErrWriteUnconfirmed
	}
	start := s.RetainedStamp()
	listing, err := s.listRetained(ctx)
	if err != nil {
		return start, counts, err
	}
	if err = s.visitRetained(ctx, listing, kind, visit, &counts); err != nil {
		return start, counts, err
	}
	if err := ctx.Err(); err != nil {
		return start, counts, err
	}
	s.mu.Lock()
	changed := s.retainedEpoch != start.Epoch || s.retainedRevision != start.Revision
	uncertain = len(s.uncertainWrites) != 0
	s.mu.Unlock()
	if uncertain {
		return start, counts, ErrWriteUnconfirmed
	}
	if changed {
		return start, counts, ErrRetainedChanged
	}
	return start, counts, nil
}

// readRetainedEntryLocked reads one listed envelope under the placement lock.
func (s *Store) readRetainedEntryLocked(id, folder string) (RetainedEntry, error) {
	item := RetainedEntry{ID: id, Archived: folder == ArchiveFolder}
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
