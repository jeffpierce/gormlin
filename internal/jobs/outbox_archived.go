package jobs

import (
	"context"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// archivedQuiet remembers the archived command jobs this process has read and found to need no delivery
// recovery. An archived job is not written to (it cannot run, and nothing delivers into it), so what the
// first read showed stays true for as long as this process runs, and its delivery epoch is this process's.
// The storage sweep never archives a job that owes its result (ResultOwed), so nearly every archived job
// lands here after one read; a job a person archived while its result was owed does not, and is read again
// by every recovery pass until it is delivered.
type archivedQuiet struct {
	mu  sync.Mutex
	ids map[string]struct{}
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

// archivedDeliveryBodies reads the archived command jobs that may still need recovery: it lists the archive
// by name, skips every id already known to be quiet, and decodes only the rest. seen holds the job ids the
// hot list already supplied.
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
		s.archived.mu.Unlock()
		if quiet {
			skipped++
			continue
		}
		file, archived, readErr := s.jobs.ReadRetained(id)
		if readErr != nil || !archived || file.Kind != Kind {
			if readErr != nil {
				s.log.Warn("archived job result unreadable", "job_id", id, "cause", readErr.Error())
			}
			continue
		}
		read++
		b, decodeErr := decodeBody(file, seam.JobTarget{})
		if decodeErr != nil {
			s.log.Warn("archived job result unreadable", "job_id", id, "cause", decodeErr.Error())
			continue
		}
		if s.archivedQuietBody(b) {
			s.archived.mu.Lock()
			if s.archived.ids == nil {
				s.archived.ids = map[string]struct{}{}
			}
			s.archived.ids[id] = struct{}{}
			s.archived.mu.Unlock()
			continue
		}
		out = append(out, b)
	}
	s.archived.mu.Lock()
	for id := range s.archived.ids {
		if _, still := present[id]; !still {
			delete(s.archived.ids, id) // deleted or restored: read afresh if it ever comes back
		}
	}
	s.archived.mu.Unlock()
	if read > 0 {
		s.log.Debug("job result recovery read archived command jobs", "module", "jobs", "archived", len(ids), "read", read, "known_quiet", skipped, "may_owe", len(out))
	}
	return out, nil
}
