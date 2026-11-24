package jobs

import (
	"context"
	"sync"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// archivedQuiet is what this process has learned by reading the archive. An archived job is not written to (it
// cannot run, and nothing delivers into it), so what the first read showed stays true for as long as this process
// runs, and its delivery epoch is this process's. Each archived file is opened at most once per process:
//
//	ids     archived command jobs found to need no delivery recovery. The storage sweep never archives a job that owes
//	        its result (ResultOwed), so nearly every archived job lands here after one read; a job a person archived
//	        while its result was owed does not, and is read again by every recovery pass until it is delivered.
//	records the record of every archived command job read (what the job list and a DAG run's evidence show).
//	foreign archived jobs of another kind. They owe no command result and their kind never changes, so they are read
//	        for their envelope fields only (the first few KB, never the body: a goal or DAG file can be 16 MB).
type archivedQuiet struct {
	mu      sync.Mutex
	ids     map[string]struct{}
	records map[string]seam.JobRecord
	foreign map[string]struct{}
	fill    sync.Mutex // one caller at a time reads what the cache lacks; the next finds it warm
}

// archivedQuietBody says whether b, read from the archive, can never need the recovery pass in this process.
func (s *Store) archivedQuietBody(b body) bool {
	w, r := b.Waiter, b.Record
	if r.State != seam.JobTerminal {
		return false
	}
	return w == nil || w.State != seam.JobWaiterTerminal || w.TransferCommandID == "" ||
		(b.Delivery != nil && b.Delivery.State == seam.JobResultEnrolled && b.DeliveryEpoch == s.deliveryEpoch)
}

// readArchived reads one archived envelope for its kind and, for a command job, its body; it remembers what it
// found. ok is false for a job that is gone or was restored since it was listed, and for one that cannot be read
// (logged with its cause).
func (s *Store) readArchived(id string) (b body, command, ok bool) {
	file, archived, hasBody, err := s.jobs.ReadRetainedKind(id, Kind)
	if err != nil || !archived {
		if err != nil && !jobfiles.IsMissing(err) {
			s.log.Warn("archived job result unreadable", "job_id", id, "cause", err.Error())
		}
		return body{}, false, false
	}
	if file.Kind != Kind {
		s.archived.mu.Lock()
		if s.archived.foreign == nil {
			s.archived.foreign = map[string]struct{}{}
		}
		s.archived.foreign[id] = struct{}{}
		s.archived.mu.Unlock()
		return body{}, false, true
	}
	if !hasBody {
		return body{}, true, false // not reachable for the kind asked for; a body that was not read is never decoded
	}
	b, err = decodeBody(file, seam.JobTarget{})
	if err != nil {
		s.log.Warn("archived job result unreadable", "job_id", id, "cause", err.Error())
		return body{}, true, false
	}
	s.archived.mu.Lock()
	if s.archived.records == nil {
		s.archived.records = map[string]seam.JobRecord{}
	}
	s.archived.records[id] = b.Record
	if s.archivedQuietBody(b) {
		if s.archived.ids == nil {
			s.archived.ids = map[string]struct{}{}
		}
		s.archived.ids[id] = struct{}{}
	}
	s.archived.mu.Unlock()
	return b, true, true
}

// forgetArchivedExcept drops what was remembered of an archived job that is no longer there (deleted or restored):
// it is read afresh if it ever comes back.
func (s *Store) forgetArchivedExcept(present map[string]struct{}) {
	s.archived.mu.Lock()
	defer s.archived.mu.Unlock()
	for id := range s.archived.ids {
		if _, still := present[id]; !still {
			delete(s.archived.ids, id)
		}
	}
	for id := range s.archived.records {
		if _, still := present[id]; !still {
			delete(s.archived.records, id)
		}
	}
	for id := range s.archived.foreign {
		if _, still := present[id]; !still {
			delete(s.archived.foreign, id)
		}
	}
}

// archivedDeliveryBodies reads the archived command jobs that may still need recovery: it lists the archive
// by name, skips every id already known to be quiet or of another kind, and decodes only the rest. seen holds the
// job ids the hot list already supplied.
func (s *Store) archivedDeliveryBodies(ctx context.Context, seen map[seam.OpaqueID]bool) ([]body, error) {
	ids, err := s.jobs.ArchivedIDs(ctx)
	if err != nil {
		return nil, err
	}
	present := make(map[string]struct{}, len(ids))
	var out []body
	skipped, read := 0, 0
	for _, id := range ids {
		present[id] = struct{}{}
		if seen[seam.OpaqueID(id)] {
			continue
		}
		s.archived.mu.Lock()
		_, quiet := s.archived.ids[id]
		_, foreign := s.archived.foreign[id]
		s.archived.mu.Unlock()
		if quiet || foreign {
			skipped++
			continue
		}
		read++
		b, command, ok := s.readArchived(id)
		if !ok || !command {
			continue
		}
		s.archived.mu.Lock()
		_, quiet = s.archived.ids[id]
		s.archived.mu.Unlock()
		if !quiet {
			out = append(out, b)
		}
	}
	s.forgetArchivedExcept(present)
	if read > 0 {
		s.log.Debug("job result recovery read archived jobs", "module", "jobs", "archived", len(ids), "read", read, "known_quiet_or_other_kind", skipped, "may_owe", len(out))
	}
	return out, nil
}
