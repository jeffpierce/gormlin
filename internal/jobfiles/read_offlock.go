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
// the read looks again (readLooks times), and it may only answer "nowhere" or "two copies" from a still, unchanged
// placement generation (placement_generation.go). Before this, every exact read held the mutex through its stats,
// open, read and decode: 'jobs home lock held long' sites 'retained read' and 'read' were 789 + 229 + 28 holds over
// 50 ms on Jeff's machine on 2026-11-29 (up to 636 ms), and four still showed on his Diagnostics after the write fix.

// readLooks is how many times a read looks for a file a concurrent move may be renaming. Each look takes the
// placement generation before it starts and after it ends, and a look that saw a move in flight, or a started move,
// is thrown away rather than answered from: a job moved over and over (archive, restore, archive...) can spoil more
// than one look, and a look that found nothing costs only a few stats to repeat. Sixteen covers a job moved
// back-to-back (the move test moves one 300 times while reading it) while keeping the worst case a bounded handful
// of stats; a read that exhausts them returns ErrPlacementKeptMoving, never "no envelope".
const readLooks = 16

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
	data, err := io.ReadAll(io.LimitReader(file, int64(filestore.FileBound())+1))
	_ = file.Close()
	if err != nil {
		return fmt.Errorf("read %s: %w", rel, err)
	}
	if len(data) > filestore.FileBound() {
		return fmt.Errorf("%s is over the %d-byte file bound", rel, filestore.FileBound())
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("decode %s: %w", rel, err)
	}
	return nil
}

// readPlacedEnvelope places id's envelope (place, which must not need the jobs-home mutex) and reads it, looking
// again when a concurrent move made the placement stale. place returns "" with a nil error for "nowhere".
//
// "Nowhere" and "two copies" are answers only from a still placement (placement_generation.go): a look that saw a
// move in flight, or a move that started under it, is repeated, and a read that never gets a still look returns
// ErrPlacementKeptMoving instead of pretending the job is gone or duplicated.
//
// The certificate is the word loaded before the look compared with one loaded after the look is complete, the open
// included. A move can begin once place has found the envelope and rename it away before the open, so the failure
// the reader then sees is the open's, not the placement's: a load taken between place and open would call that
// answer still and report a job that is sitting in the other home as missing (gormlin_bugs:350).
func (s *Store) readPlacedEnvelope(id string, place func() (string, error)) (Job, string, error) {
	var last error
	lastHome := ""
	for look := 1; look <= readLooks; look++ {
		before := s.placementWord(id)
		home, err := place()
		lastHome = home
		if err == nil && home == "" {
			err = fmt.Errorf("job %s is in neither home: %w", id, os.ErrNotExist)
		}
		var job Job
		if err == nil {
			if hook := placementLookHook; hook != nil {
				// A test starts a move here: the last instant before the open, which is what the certificate must
				// cover as well as the placement (placement_generation.go).
				hook()
			}
			job, err = s.readActiveExactIn(home, id)
		}
		// Loaded past both the placement and the open, never between them.
		settled := placementStill(before) && before == s.placementWord(id)
		if err == nil {
			s.noteKindHint(job)
			return job, home, nil
		}
		last = err
		if !placementUnsettled(err) {
			return Job{}, home, err // an unreadable or invalid envelope: no second look changes it
		}
		if settled {
			// A still placement's own answer, even "nowhere" and even "two copies".
			return Job{}, home, err
		}
		// The read saw a move, not an answer: look again, from the placement.
	}
	return Job{}, "", s.placementKeptMoving(id, s.placementKind(id, lastHome), last)
}
