package jobs

import (
	"context"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// List pages one principal's jobs, newest first: the jobs folder and the archived command jobs (a job the storage
// sweep archived is still a job the person ran). A page that starts at the newest job is made from the newest hot
// jobs without waiting for the full index (allForPage); a page that continues from a cursor decodes all command
// bodies in the active-folder index before paging. The archived command jobs come from memory only (archivedCached): a click on the Jobs panel never
// waits for the archive to be read. Until the background warm-up has read them all, the list lacks the unread ones.
func (s *Store) List(ctx context.Context, query seam.JobListQuery) (page seam.JobList, err error) {
	limit := query.Limit
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 {
		return seam.JobList{}, jobErr(seam.CodeJobInvalid, "job list limit is outside the bounded range")
	}
	if query.State != "" && query.State != seam.JobListUnfinished {
		return seam.JobList{}, jobErr(seam.CodeJobInvalid, "job list state must be empty or unfinished")
	}
	unfinished := query.State == seam.JobListUnfinished
	started := time.Now()
	var lockWait, scan time.Duration
	var decoded, candidates int
	defer func() {
		fields := []any{"module", "jobs", "limit", limit, "state", query.State, "cursor", query.BeforeJobID, "decoded", decoded, "candidates", candidates,
			"rows", len(page.Jobs), "has_more", page.NextCursor != "", "lock_wait_ms", lockWait.Milliseconds(),
			"scan_ms", scan.Milliseconds(), "elapsed_ms", time.Since(started).Milliseconds()}
		if err != nil {
			s.log.Debug("command jobs list read failed", append(fields, "cause", err)...)
			return
		}
		s.log.Debug("command jobs list read", fields...)
	}()
	s.mu.Lock()
	scanStarted := time.Now()
	lockWait = scanStarted.Sub(started)
	// unfinished reads only the jobs that have not ended (the active set, each by id) and never the archive: a
	// finished job is the only kind that is archived, so the answer is the same however many jobs are retained.
	// Any other first page is read newest-first without waiting for the full index (allForPage).
	var all []body
	if unfinished {
		all, err = s.activeBodies()
	} else {
		all, err = s.allForPage(query, limit)
	}
	scan = time.Since(scanStarted)
	s.mu.Unlock()
	if err != nil {
		return seam.JobList{}, err
	}
	decoded = len(all)
	records := make([]seam.JobRecord, 0, len(all))
	for _, b := range all {
		if unfinished && b.Record.State == seam.JobTerminal {
			continue
		}
		records = append(records, b.Record)
	}
	if !unfinished {
		if records, err = s.withArchivedCached(ctx, records); err != nil {
			return seam.JobList{}, err
		}
	}
	scoped := make([]seam.JobRecord, 0, len(records))
	for _, r := range records {
		if (query.HostID != "" && r.Producer.HostID == query.HostID) || (query.OwnerMachineID != "" && r.Owner.MachineID == query.OwnerMachineID) {
			scoped = append(scoped, r)
		}
	}
	candidates = len(scoped)
	sort.Slice(scoped, func(i, j int) bool {
		if !scoped[i].CreatedAt.Equal(scoped[j].CreatedAt) {
			return scoped[i].CreatedAt.After(scoped[j].CreatedAt)
		}
		return scoped[i].JobID > scoped[j].JobID
	})
	if query.BeforeJobID != "" {
		at := -1
		for i, r := range scoped {
			if r.JobID == query.BeforeJobID {
				at = i
				break
			}
		}
		if at < 0 {
			return seam.JobList{}, jobErr(seam.CodeJobMissing, "job list cursor was not found")
		}
		scoped = scoped[at+1:]
	}
	result := seam.JobList{Jobs: scoped}
	if len(scoped) > limit {
		result.Jobs = scoped[:limit]
		result.NextCursor = result.Jobs[limit-1].JobID
	}
	if result.Jobs == nil {
		result.Jobs = []seam.JobRecord{}
	}
	return result, nil
}

// Active reads the jobs whose record is not terminal and makes them the active
// set. It is the startup recovery scan, so it runs before any admission of this
// process; it reads only the unfinished jobs (activeBodies), not the folder.
func (s *Store) Active(context.Context) ([]seam.JobRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.activeBodies()
	if err != nil {
		return nil, err
	}
	s.active = map[seam.JobTarget]struct{}{}
	jobs := make([]seam.JobRecord, 0)
	for _, b := range all {
		if b.Record.State != seam.JobTerminal {
			jobs = append(jobs, b.Record)
			s.active[b.Record.JobTarget] = struct{}{}
		}
	}
	return jobs, nil
}

// JobsForRun returns the jobs started by a DAG run, oldest first, including those the storage sweep archived: the
// run's evidence and history list them.
func (s *Store) JobsForRun(ctx context.Context, run seam.OpaqueID) ([]seam.JobRecord, error) {
	s.mu.Lock()
	all, err := s.all()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	records := make([]seam.JobRecord, 0, len(all))
	for _, b := range all {
		records = append(records, b.Record)
	}
	records, err = s.withArchived(ctx, records)
	if err != nil {
		return nil, err
	}
	jobs := make([]seam.JobRecord, 0)
	for _, r := range records {
		if r.Producer.Upstream != nil && r.Producer.Upstream.RunID == run {
			jobs = append(jobs, r)
		}
	}
	sort.SliceStable(jobs, func(i, j int) bool {
		if !jobs[i].CreatedAt.Equal(jobs[j].CreatedAt) {
			return jobs[i].CreatedAt.Before(jobs[j].CreatedAt)
		}
		return jobs[i].JobID < jobs[j].JobID
	})
	return jobs, nil
}
