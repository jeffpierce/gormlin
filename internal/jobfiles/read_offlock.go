package jobfiles

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// Reads never wait on the jobs-home mutex; only writes (and moves and deletes, which are writes) take it.
// Jeff, 2026-11-29 ~15:3x PT: 'reads waiting on a mutex is a smell, only writes should'.
//
// What a read needs is already safe without it:
//   - where the file is: uniqueLocked/uniqueInKind only stat files and consult the kind and archive-month maps, which
//     have their own small mutexes held for map access, never for I/O (the month index is read once at open,
//     readArchiveMonthsAtOpen). Pinned writers have looked files up this way, outside the mutex, for weeks.
//   - the file itself: opened sharing delete (openExactEnvelope), read whole, decoded after. A move or delete of the
//     job renames or removes the file while the handle is open and does not wait for it; a replace renames a temp
//     file over it, and on Windows waits out the open handle for a bounded time (filestore replaceRetry). The reader
//     gets one whole version as of some instant during the call.
//   - the kind to look in first: kindHints, a lock-free map filled by reads and writes. A stale or missing hint only
//     changes the order folders are looked in (uniqueLocked falls back to every kind).
//
// A move is one rename, so a lookup that straddles it can find the file nowhere, or find it and then fail the open;
// the read looks again (readLooks times). Before this, every exact read held the mutex through its stats, open, read
// and decode: 'jobs home lock held long' sites 'retained read' and 'read' were 789 + 229 + 28 holds over 50 ms on
// Jeff's machine on 2026-11-29 (up to 636 ms), and four still showed on his Diagnostics after the write fix.

// readLooks is how many times a read looks for a file a concurrent move may be renaming. Two looks straddle at most
// one rename; the third covers a move immediately followed by another (archive, then restore).
const readLooks = 3

// errConflictingCopies marks a lookup that found a job's file in two homes. Under the jobs-home mutex that is real
// (both preserved, repair needed). Without it, two stats can straddle one rename and see the same file twice; a
// reader looks again and reports the conflict only if every look sees it.
var errConflictingCopies = errors.New("conflicting copies")

// kindHint is the kind id was last read or written as ("" when unknown), without the jobs-home mutex.
func (s *Store) kindHint(id string) string {
	if kind, ok := s.kindHints.Load(id); ok {
		return kind.(string)
	}
	return ""
}

func (s *Store) noteKindHint(job Job) {
	if job.ID != "" && job.Kind != "" {
		s.kindHints.Store(job.ID, job.Kind)
	}
}

// readJSONShared decodes rel, read whole through a handle that shares delete (filestore.ReadJSON's os.Open does not
// share delete on Windows, so a move or removal of the file would fail against it). A missing file satisfies
// errors.Is(err, os.ErrNotExist).
func (s *Store) readJSONShared(rel string, v any) error {
	abs, err := s.files.Path(rel)
	if err != nil {
		return err
	}
	file, err := openExactEnvelope(abs)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(file, filestore.MaxFileBytes+1))
	_ = file.Close()
	if err != nil {
		return fmt.Errorf("read %s: %w", rel, err)
	}
	if len(data) > filestore.MaxFileBytes {
		return fmt.Errorf("%s is over the %d-byte file bound", rel, filestore.MaxFileBytes)
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("decode %s: %w", rel, err)
	}
	return nil
}

// readPlacedEnvelope places id's envelope (place, which must not need the jobs-home mutex) and reads it, looking
// again when a concurrent move made the placement stale. place returns "" with a nil error for "nowhere".
func (s *Store) readPlacedEnvelope(id string, place func() (string, error)) (Job, string, error) {
	var lastErr error
	for look := 1; look <= readLooks; look++ {
		home, err := place()
		if errors.Is(err, errConflictingCopies) && look < readLooks {
			lastErr = err
			continue // two stats straddled one move: look again
		}
		if err != nil {
			return Job{}, home, err
		}
		if home == "" {
			lastErr = nil
			continue // nowhere right now: a move may be between its unlink and link on some filesystems; look again
		}
		job, err := s.readActiveExactIn(home, id)
		if errors.Is(err, os.ErrNotExist) {
			lastErr = err
			continue // moved or deleted between the placement and the open
		}
		if err == nil {
			s.noteKindHint(job)
		}
		return job, home, err
	}
	if lastErr == nil {
		lastErr = os.ErrNotExist
	}
	return Job{}, "", lastErr
}
