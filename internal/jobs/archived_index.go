package jobs

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// archivedRecords returns the record of every archived command job. The archive is listed by name; a job this
// process has not read yet is read once (outbox_archived.go keeps what it found), so the first call after a start
// pays for the archive and every later one only for what was archived since. It takes no Store lock while it reads:
// callers merge it with the hot jobs they already hold, and a job that moved between the two reads appears in
// both, never in neither (the hot list is read first), so callers drop duplicates by job id.
func (s *Store) archivedRecords(ctx context.Context) ([]seam.JobRecord, error) {
	ids, err := s.jobs.ArchivedIDs(ctx)
	if err != nil {
		return nil, storeErr("list archived job files", err)
	}
	s.archived.fill.Lock()
	defer s.archived.fill.Unlock()
	present := make(map[string]struct{}, len(ids))
	out := make([]seam.JobRecord, 0, len(ids))
	read := 0
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		present[id] = struct{}{}
		s.archived.mu.Lock()
		record, known := s.archived.records[id]
		_, foreign := s.archived.foreign[id]
		s.archived.mu.Unlock()
		if foreign {
			continue
		}
		if !known {
			read++
			if _, command, ok := s.readArchived(id); !ok || !command {
				continue
			}
			s.archived.mu.Lock()
			record, known = s.archived.records[id]
			s.archived.mu.Unlock()
		}
		if known {
			out = append(out, record)
		}
	}
	s.forgetArchivedExcept(present)
	if read > 0 {
		s.log.Debug("archived command jobs read for the job list", "module", "jobs", "archived", len(ids), "read", read, "command_jobs", len(out))
	}
	return out, nil
}

// withArchived adds the archived command jobs to hot, dropping any that is in both.
func (s *Store) withArchived(ctx context.Context, hot []seam.JobRecord) ([]seam.JobRecord, error) {
	archived, err := s.archivedRecords(ctx)
	if err != nil {
		return nil, err
	}
	have := make(map[seam.OpaqueID]struct{}, len(hot))
	for _, r := range hot {
		have[r.JobID] = struct{}{}
	}
	for _, r := range archived {
		if _, dup := have[r.JobID]; !dup {
			hot = append(hot, r)
		}
	}
	return hot, nil
}
