package jobfiles

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// readSidecarUnlocked is ReadSidecar's read. The jobs-home mutex is held only for the placement (where the job's
// envelope and this sidecar are: a few stats); the file is opened sharing delete, read whole and closed outside it,
// and decoded after the handle is closed. A run's review sidecar is up to ~10 MB and its decode took 50-200 ms
// under the mutex at boot, so every archived job read and control write queued behind the review book's load.
//
// Outside the mutex a concurrent move (archive, unarchive) may rename the file between the placement and the
// open; the read then finds nothing and asks for the placement once more. Once open, sharing delete lets the move
// rename it under the handle, and the read returns that one whole version. A replace (WriteSidecar) renames a temp
// file over this one, so the reader sees the old or the new version, never a mix; on Windows that rename is refused
// while this handle is open, and the writer retries it for a bounded time and logs that it waited
// (filestore replaceRetry): the handle is open only for the read of the bytes, not their decode.
//
// A placement that comes back "this job has no envelope", or the open's not-exist, is a move's gap unless the job's
// placement generation was still and unchanged across the look (placement_generation.go): the gap is between the
// two renames, so both the placement and the open can land in it. ReadRetained has the same rule; the read that
// straddled a move looks again and only a settled read says the job or the sidecar is not there.
func (s *Store) readSidecarUnlocked(id, ext string, v any) (err error) {
	started := time.Now()
	var wait, held, read, decode time.Duration
	attempts, size := 0, 0
	defer func() {
		s.sidecarReadReceipt(id, ext, attempts, size, wait, held, read, decode, time.Since(started), err)
	}()
	var rel string
	var data []byte
	for {
		attempts++
		before := s.placementWord(id)
		// No jobs-home mutex: the placement is stats and the kind/month maps (read_offlock.go). wait and held stay 0.
		rel, err = s.sidecarPath(id, ext)
		if err == nil {
			if hook := sidecarPlacementLookHook; hook != nil {
				hook()
			}
			readFrom := time.Now()
			data, err = s.readSidecarFile(rel)
			read += time.Since(readFrom)
		}
		if err == nil {
			break
		}
		if !placementUnsettled(err) {
			return err // an unreadable folder, or a path this root refuses: no second look changes it
		}
		// Loaded past both the placement and the open, never between them.
		if placementStill(before) && before == s.placementWord(id) {
			return err // a still placement's own answer: the job or the sidecar is not there
		}
		if attempts >= readLooks {
			return s.placementKeptMoving(id, s.placementKind(id, ""), err)
		}
	}
	size = len(data)
	decodeFrom := time.Now()
	err = json.Unmarshal(data, v)
	decode = time.Since(decodeFrom)
	if err != nil {
		return fmt.Errorf("decode %s: %w", rel, err)
	}
	return nil
}

// readSidecarFile reads rel whole through a handle that shares delete, bounded like every filestore read.
func (s *Store) readSidecarFile(rel string) ([]byte, error) {
	abs, err := s.files.Path(rel)
	if err != nil {
		return nil, err
	}
	file, err := openExactEnvelope(abs)
	if err != nil {
		return nil, err
	}
	return readAndCloseSidecar(file, rel)
}

func readAndCloseSidecar(file io.ReadCloser, rel string) (data []byte, err error) {
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			closeErr = fmt.Errorf("close %s: %w", rel, closeErr)
			if err == nil {
				err = closeErr
			} else {
				err = errors.Join(err, closeErr)
			}
		}
	}()
	data, err = io.ReadAll(io.LimitReader(file, int64(filestore.FileBound())+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", rel, err)
	}
	if len(data) > filestore.FileBound() {
		return nil, fmt.Errorf("%s is over the %d-byte file bound", rel, filestore.FileBound())
	}
	return data, nil
}

// sidecarReadReceipt records one ReadSidecar: how long it waited for and held the jobs-home mutex (placement only),
// how long the file read and the decode took outside it, how many placements it needed (2 = the file moved or is
// absent), and the outcome. Warn when the wait passed lockSlow (the holder's "jobs home lock held long" line names
// who made it wait); Debug when the call took lockNoted or more, needed a second placement, or failed.
func (s *Store) sidecarReadReceipt(id, ext string, attempts, size int, wait, held, read, decode, elapsed time.Duration, err error) {
	attrs := []any{"module", "jobs", "job_id", id, "ext", ext, "caller", callerOutsideJobfiles(), "attempts", attempts, "bytes", size,
		"lock_wait_us", wait.Microseconds(), "lock_held_us", held.Microseconds(), "read_us", read.Microseconds(),
		"decode_us", decode.Microseconds(), "elapsed_us", elapsed.Microseconds(), "ok", err == nil}
	if err != nil {
		attrs = append(attrs, "cause", err.Error(), "missing", errors.Is(err, os.ErrNotExist))
	}
	switch {
	case wait > lockSlow:
		s.log.Warn("job sidecar read", append(attrs, "effect", "this read waited for another holder of the jobs-home mutex")...)
	case elapsed >= lockNoted || attempts > 1 || err != nil:
		s.log.Debug("job sidecar read", attrs...)
	}
}
