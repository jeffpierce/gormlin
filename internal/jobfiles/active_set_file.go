package jobfiles

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// The active set lives in its own folder, never in jobs/ (a file there would
// be listed as a job). Two files:
//
//	jobs-index/active.json    the set, written whole and atomically (temp + rename)
//	jobs-index/active.pending exists from just before an envelope changes on
//	                          disk until the set that includes the change is
//	                          saved; a start that finds it does not trust the file
const (
	activeSetFile    = "jobs-index/active.json"
	activeSetMarker  = "jobs-index/active.pending"
	activeSetVersion = 2 // 2: finished jobs of a tracked kind (child) are held too
	// activeSetDebounce lets a burst of changes share one save and keeps the
	// marker up through the burst.
	activeSetDebounce = 100 * time.Millisecond
)

type activeSetDoc struct {
	Version int       `json:"version"`
	SavedAt time.Time `json:"saved_at"`
	Jobs    []Job     `json:"jobs"`
}

// loadActiveSetFile reads the persisted set. A non-empty cause means the file
// cannot be trusted and says why.
func (s *Store) loadActiveSetFile() (jobs map[string]Job, size int64, cause string) {
	marker, err := s.files.Path(activeSetMarker)
	if err != nil {
		return nil, 0, "active set path unavailable: " + err.Error()
	}
	if _, err := os.Stat(marker); err == nil {
		return nil, 0, "previous process ended with unsaved job changes (pending marker present)"
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, 0, "pending marker unreadable: " + err.Error()
	}
	name, err := s.files.Path(activeSetFile)
	if err != nil {
		return nil, 0, "active set path unavailable: " + err.Error()
	}
	data, err := os.ReadFile(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, "no active set file"
	}
	if err != nil {
		return nil, 0, "active set file unreadable: " + err.Error()
	}
	if err := filestore.CheckFileRead(activeSetFile, int64(len(data))); err != nil {
		return nil, int64(len(data)), "active set file unreadable: " + err.Error()
	}
	var doc activeSetDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, int64(len(data)), "active set file undecodable: " + err.Error()
	}
	if doc.Version != activeSetVersion {
		return nil, int64(len(data)), fmt.Sprintf("active set file version %d, want %d", doc.Version, activeSetVersion)
	}
	jobs = make(map[string]Job, len(doc.Jobs))
	for _, job := range doc.Jobs {
		if _, err := path(job.ID); err != nil || job.Kind == "" || job.State == "" || !keptInSet(job) {
			return nil, int64(len(data)), fmt.Sprintf("active set file has an invalid entry %q", job.ID)
		}
		if _, dup := jobs[job.ID]; dup {
			return nil, int64(len(data)), fmt.Sprintf("active set file lists %q twice", job.ID)
		}
		job.Body = nil
		jobs[job.ID] = job
	}
	return jobs, int64(len(data)), ""
}

// writeActiveMarker creates the pending marker durably (file synced).
func (s *Store) writeActiveMarker() error {
	return s.writePendingMarker(activeSetMarker)
}

func (s *Store) writePendingMarker(rel string) error {
	name, err := s.files.Path(rel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(time.Now().UTC().Format(time.RFC3339Nano) + "\n")
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}

// asetKickLocked starts the persister if it is not running.
func (s *Store) asetKickLocked() {
	a := &s.aset
	if a.writing || a.noPersist {
		return
	}
	a.writing = true
	go s.asetPersistLoop()
}

// asetPersistLoop saves the set after a quiet moment and then lowers the
// pending marker. It lowers the marker, under mu, only when nothing changed
// since the snapshot it saved and no envelope write is still in flight (an
// in-flight write is in writesInFlight). It exits when there is nothing left
// to save, so no goroutine outlives a quiet store.
func (s *Store) asetPersistLoop() {
	a := &s.aset
	for {
		s.mu.Lock()
		skip := a.flushNow
		s.mu.Unlock()
		if !skip {
			time.Sleep(activeSetDebounce)
		}
		s.mu.Lock()
		if !a.on || (a.saved == a.seq && !a.marker) {
			a.writing, a.flushNow = false, false
			s.mu.Unlock()
			return
		}
		if a.saved != a.seq {
			seq := a.seq
			doc := activeSetDoc{Version: activeSetVersion, SavedAt: time.Now().UTC(), Jobs: make([]Job, 0, len(a.jobs))}
			for _, job := range a.jobs {
				doc.Jobs = append(doc.Jobs, job)
			}
			s.mu.Unlock()
			sortJobs(doc.Jobs)
			started := time.Now()
			err := s.files.WriteJSON(activeSetFile, doc)
			s.mu.Lock()
			if err != nil {
				a.writing, a.flushNow = false, false
				s.mu.Unlock()
				s.log.Error("jobs active set not saved", "module", "jobs", "jobs", len(doc.Jobs), "error", err.Error(),
					"effect", "the pending marker stays; the next start rebuilds the set from the full index")
				return
			}
			if a.on {
				a.saved = seq
			}
			s.mu.Unlock()
			s.log.Debug("jobs active set saved", "module", "jobs", "jobs", len(doc.Jobs), "elapsed_ms", time.Since(started).Milliseconds())
			s.mu.Lock()
		}
		if a.on && a.marker && a.saved == a.seq && len(s.writesInFlight) == 0 {
			if err := s.files.Remove(activeSetMarker); err != nil {
				a.writing, a.flushNow = false, false
				s.mu.Unlock()
				s.log.Error("jobs active set marker not removed", "module", "jobs", "error", err.Error(),
					"effect", "the next start rebuilds the set from the full index")
				return
			}
			a.marker = false
		}
		done := !a.on || (a.saved == a.seq && !a.marker)
		if done {
			a.writing, a.flushNow = false, false
		}
		s.mu.Unlock()
		if done {
			return
		}
	}
}

// FlushActiveSet blocks until the saved set includes every change made so far
// and the pending marker is down, or wait runs out. A store whose set was
// never opened, or is off, has nothing to save and returns nil. Composition
// calls it at shutdown; Close calls it too.
func (s *Store) FlushActiveSet(wait time.Duration) error {
	deadline := time.Now().Add(wait)
	for {
		s.mu.Lock()
		a := &s.aset
		switch {
		case !a.on:
			s.mu.Unlock()
			return nil
		case a.noPersist:
			s.mu.Unlock()
			return errors.New("active set persistence is disabled")
		case a.saved == a.seq && !a.marker:
			s.mu.Unlock()
			return nil
		}
		a.flushNow = true
		s.asetKickLocked()
		s.mu.Unlock()
		if time.Now().After(deadline) {
			return fmt.Errorf("active set not saved within %s", wait)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// flushActiveSetAtClose saves the set before the wrapper closes; a failure is
// logged, never fatal: the pending marker makes the next start rebuild.
func (s *Store) flushActiveSetAtClose() {
	if !s.aset.inUse.Load() {
		return
	}
	if err := s.FlushActiveSet(2 * time.Second); err != nil {
		s.log.Warn("jobs active set not saved at close", "module", "jobs", "error", err.Error(),
			"effect", "the next start rebuilds the set from the full index")
	}
}
