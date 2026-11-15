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

// ArchiveStamp is an in-process snapshot boundary. A restart changes Epoch.
type ArchiveStamp struct {
	Epoch    string
	Revision uint64
}

var ErrArchiveChanged = errors.New("archive changed during discovery; refresh the list")

func (s *Store) ArchiveStamp() ArchiveStamp {
	finish, err := s.beginUse()
	if err != nil {
		return ArchiveStamp{}
	}
	defer finish()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.archiveEpoch == "" {
		s.archiveEpoch = string(seam.NewOpaqueID())
	}
	return ArchiveStamp{Epoch: s.archiveEpoch, Revision: s.archiveRevision}
}

// ScanArchived streams retained envelopes without holding the placement lock
// across visit. An unreadable or ambiguous item is reported to visit, never
// silently skipped. All mediated archive mutations invalidate the scan.
func (s *Store) ScanArchived(ctx context.Context, visit func(Job, error) error) (ArchiveStamp, error) {
	finish, err := s.beginUse()
	if err != nil {
		return ArchiveStamp{}, err
	}
	defer finish()
	start := s.ArchiveStamp()
	if err := s.checkArchiveSnapshot(start); err != nil {
		return start, err
	}
	if err := ctx.Err(); err != nil {
		return start, err
	}
	path, err := s.files.Path(ArchiveFolder)
	if err != nil {
		return start, err
	}
	dir, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return start, s.checkArchiveSnapshot(start)
	}
	if err != nil {
		return start, err
	}
	defer dir.Close()
	for {
		if err := ctx.Err(); err != nil {
			return start, err
		}
		entries, readErr := dir.ReadDir(64)
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return start, err
			}
			name := entry.Name()
			if !strings.HasSuffix(name, ".json") || strings.HasPrefix(name, ".") {
				continue
			}
			id := strings.TrimSuffix(name, ".json")
			var job Job
			var itemErr error
			if entry.IsDir() || !validID.MatchString(id) {
				itemErr = fmt.Errorf("archived envelope has an invalid file identity")
			} else {
				var archived bool
				job, archived, itemErr = s.ReadRetained(id)
				if itemErr == nil && !archived {
					itemErr = fmt.Errorf("archived envelope moved during discovery")
				}
			}
			// Replay facts are internal retained evidence, not archive rows.
			// The strict replay inventory uses ScanRetained and still sees them.
			if itemErr == nil && job.Kind == DAGReplayKind {
				if _, replayErr := validateDAGReplayRecord(job); replayErr != nil {
					itemErr = replayErr
				} else {
					continue
				}
			}
			if err := visit(job, itemErr); err != nil {
				return start, err
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return start, readErr
		}
	}
	return start, s.checkArchiveSnapshot(start)
}

func (s *Store) checkArchiveSnapshot(stamp ArchiveStamp) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, attempt := range s.uncertainWrites {
		if attempt.home == ArchiveFolder {
			return ErrWriteUnconfirmed
		}
	}
	if s.archiveEpoch != stamp.Epoch || s.archiveRevision != stamp.Revision {
		return ErrArchiveChanged
	}
	return nil
}
