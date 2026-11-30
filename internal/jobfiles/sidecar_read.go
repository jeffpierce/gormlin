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
// envelope and this sidecar are: a few stats) and the open of the file; the bytes are read and the handle closed
// outside it, and decoded after the handle is closed. A run's review sidecar is up to ~10 MB and its decode took
// 50-200 ms under the mutex at boot, so every archived job read and control write queued behind the review book's
// load.
//
// The open is under the mutex because moves (archive, unarchive) rename the job's files under it: a handle opened
// at the placement the mutex just gave is the file at that placement, so a concurrent move can no longer make the
// read find nothing for a sidecar that exists. (An open outside the mutex, retried once on "not found", failed when
// the job moved and moved back across the two tries; the read then said the sidecar was missing.) Once open, the
// handle shares delete, so a later move renames the file under it and the read returns that one whole version. A
// replace (WriteSidecar) renames a temp file over this one, so the reader sees the old or the new version, never a
// mix; on Windows that rename is refused while this handle is open, and the writer retries it for a bounded time
// and logs that it waited (filestore replaceRetry): the handle is open only for the read of the bytes, not their
// decode. Not found under the mutex means the sidecar is absent at the job's current placement.
func (s *Store) readSidecarUnlocked(id, ext string, v any) (err error) {
	site := "sidecar read " + ext
	started := time.Now()
	var wait, held, read, decode time.Duration
	size := 0
	defer func() {
		s.sidecarReadReceipt(id, ext, size, wait, held, read, decode, time.Since(started), err)
	}()
	asked := time.Now()
	s.mu.Lock()
	got := time.Now()
	rel, err := s.sidecarPathLocked(id, ext)
	var file *os.File
	if err == nil {
		file, err = s.openSidecarFile(rel)
	}
	held = time.Since(got)
	s.mu.Unlock()
	wait = got.Sub(asked)
	s.lockReceipt(site, wait, held)
	if err != nil {
		return err
	}
	readFrom := time.Now()
	data, err := readSidecarHandle(file, rel)
	read = time.Since(readFrom)
	if err != nil {
		return err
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

// openSidecarFile opens rel through a handle that shares delete. A missing file satisfies errors.Is(err,
// os.ErrNotExist).
func (s *Store) openSidecarFile(rel string) (*os.File, error) {
	abs, err := s.files.Path(rel)
	if err != nil {
		return nil, err
	}
	return openExactEnvelope(abs)
}

// readSidecarHandle reads file whole, bounded like every filestore read, and closes it. A close failure after a
// whole read is part of the error, not dropped.
func readSidecarHandle(file *os.File, rel string) (data []byte, err error) {
	defer func() {
		if closeErr := file.Close(); closeErr != nil && err == nil {
			data, err = nil, fmt.Errorf("close %s: %w", rel, closeErr)
		}
	}()
	data, err = io.ReadAll(io.LimitReader(file, filestore.MaxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", rel, err)
	}
	if len(data) > filestore.MaxFileBytes {
		return nil, fmt.Errorf("%s is over the %d-byte file bound", rel, filestore.MaxFileBytes)
	}
	return data, nil
}

// sidecarReadReceipt records one ReadSidecar: how long it waited for and held the jobs-home mutex (placement and
// open), how long the file read and the decode took outside it, and the outcome. Warn when the wait passed lockSlow
// (the holder's "jobs home lock held long" line names who made it wait); Debug when the call took lockNoted or more,
// or failed.
func (s *Store) sidecarReadReceipt(id, ext string, size int, wait, held, read, decode, elapsed time.Duration, err error) {
	attrs := []any{"module", "jobs", "job_id", id, "ext", ext, "caller", callerOutsideJobfiles(), "bytes", size,
		"lock_wait_us", wait.Microseconds(), "lock_held_us", held.Microseconds(), "read_us", read.Microseconds(),
		"decode_us", decode.Microseconds(), "elapsed_us", elapsed.Microseconds(), "ok", err == nil}
	if err != nil {
		attrs = append(attrs, "cause", err.Error(), "missing", errors.Is(err, os.ErrNotExist))
	}
	switch {
	case wait > lockSlow:
		s.log.Warn("job sidecar read", append(attrs, "effect", "this read waited for another holder of the jobs-home mutex")...)
	case elapsed >= lockNoted || err != nil:
		s.log.Debug("job sidecar read", attrs...)
	}
}
