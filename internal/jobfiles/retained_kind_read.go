package jobfiles

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

// ReadRetainedKind is ReadRetained for a caller that wants the body of one kind only. A job of another kind that
// is larger than the header read (headerRead) comes back with its envelope fields and no Body, read from the
// first few KB of its file however large the body is; hasBody says which. A file larger than that whose first
// bytes are not a job's envelope header is refused with ErrHeaderUnrecognized, never read whole.
// A job of the kind asked for, or any
// small file, is read whole. The archived flag is the home the file was found in.
//
// The jobs-home mutex is held only to learn which home holds the file (two stats) and, once the file is read,
// to remember an archived result (retained_kind_cache.go). The file itself is opened and read outside it, with
// share-delete access, so thousands of these reads in a row (the archive warm-up, two job stores at boot) never
// make another reader or a control write wait behind a disk read. An archived file is immutable while it stays
// in the archive; a result is remembered only with the file's size and modification time and is used again only
// while the file still has them. Each call logs lock_wait_us (waiting for the mutex) and lock_held_us (holding
// it) separately: Debug when the call took 5 ms or more (lockNoted), Warn only when the wait passed 50 ms (then the
// holder's own "jobs home lock held long" line names who made it wait).
func (s *Store) ReadRetainedKind(id, kind string) (job Job, archived, hasBody bool, err error) {
	finish, err := s.beginUse()
	if err != nil {
		return Job{}, false, false, err
	}
	defer finish()
	if _, err := path(id); err != nil {
		return Job{}, false, false, err
	}
	started := time.Now()
	var wait, held time.Duration
	lock := func() {
		asked := time.Now()
		s.mu.Lock()
		wait += time.Since(asked)
	}
	unlock := func(got time.Time) {
		held += time.Since(got)
		s.mu.Unlock()
	}
	cache := "off"
	defer func() {
		elapsed := time.Since(started)
		switch {
		case wait > lockSlow:
			s.log.Warn("retained job read", "module", "jobs", "job_id", id, "kind", kind, "archived", archived, "cache", cache,
				"lock_wait_us", wait.Microseconds(), "lock_held_us", held.Microseconds(), "elapsed_us", elapsed.Microseconds(), "ok", err == nil,
				"effect", "this read waited for another holder of the jobs-home mutex")
		case elapsed >= lockNoted || err != nil:
			s.log.Debug("retained job read", "module", "jobs", "job_id", id, "kind", kind, "archived", archived, "cache", cache,
				"lock_wait_us", wait.Microseconds(), "lock_held_us", held.Microseconds(), "elapsed_us", elapsed.Microseconds(), "ok", err == nil)
		}
	}()
	for attempt := 0; ; attempt++ {
		lock()
		got := time.Now()
		folder, ferr := s.jobFolderLocked(id)
		unlock(got)
		if ferr != nil {
			return Job{}, false, false, ferr
		}
		if folder == ArchiveFolder {
			if cached, ok := s.keptKindRead(id, kind); ok {
				cache = "hit"
				return cached.job, true, cached.hasBody, nil
			}
			cache = "miss"
		}
		identity, _ := s.envelopeIdentity(folder, id)
		raw := s.readRawEnvelope(folder, id, false, kind, true)
		if raw.gone && attempt == 0 {
			continue // moved between the placement check and the read: look again
		}
		job, hasBody, err = s.decodeRetainedKind(folder, id, raw)
		if err != nil {
			return Job{}, false, false, err
		}
		if folder == ArchiveFolder && identity.known {
			lock()
			got := time.Now()
			s.keepKindReadLocked(id, kind, identity, job, hasBody)
			unlock(got)
		}
		return job, folder == ArchiveFolder, hasBody, nil
	}
}

// decodeRetainedKind turns the raw read of ReadRetainedKind into the job it returns.
func (s *Store) decodeRetainedKind(folder, id string, raw rawEnvelope) (job Job, hasBody bool, err error) {
	switch {
	case raw.gone:
		return Job{}, false, fmt.Errorf("job %s: %w", id, os.ErrNotExist)
	case raw.err != nil:
		return Job{}, false, raw.err
	case raw.headerOnly:
		return raw.header, false, nil
	}
	if err := json.Unmarshal(raw.data, &job); err != nil {
		return Job{}, false, fmt.Errorf("decode %s/%s.json: %w", folder, id, err)
	}
	if job.ID != id || job.Kind == "" || job.State == "" {
		return Job{}, false, fmt.Errorf("job %s has an invalid envelope", id)
	}
	return job, true, nil
}
