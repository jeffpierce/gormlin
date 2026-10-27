package jobs

import (
	"context"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// List pages one principal's jobs, newest first. Every call reads the job
// folder; the folder is bounded by seam.JobMaxRecords.
func (s *Store) List(_ context.Context, query seam.JobListQuery) (seam.JobList, error) {
	if query.PrincipalID == "" || (query.HostID == "") == (query.OwnerMachineID == "") {
		return seam.JobList{}, jobErr(seam.CodeJobInvalid, "job list requires principal and exactly one host or owner-machine scope")
	}
	limit := query.Limit
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 {
		return seam.JobList{}, jobErr(seam.CodeJobInvalid, "job list limit is outside the bounded range")
	}
	s.mu.Lock()
	all, err := s.all()
	s.mu.Unlock()
	if err != nil {
		return seam.JobList{}, err
	}
	scoped := make([]seam.JobRecord, 0, len(all))
	for _, b := range all {
		r := b.Record
		if r.Producer.PrincipalID != query.PrincipalID {
			continue
		}
		if (query.HostID != "" && r.Producer.HostID == query.HostID) || (query.OwnerMachineID != "" && r.Owner.MachineID == query.OwnerMachineID) {
			scoped = append(scoped, r)
		}
	}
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

// Active reads the folder for jobs whose record is not terminal and makes them
// the active set. It is the startup recovery scan, so it runs before any
// admission of this process.
func (s *Store) Active(context.Context) ([]seam.JobRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.all()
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

// JobsForRun returns the jobs started by a DAG run, oldest first.
func (s *Store) JobsForRun(_ context.Context, run seam.OpaqueID) ([]seam.JobRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.all()
	if err != nil {
		return nil, err
	}
	jobs := make([]seam.JobRecord, 0)
	for _, b := range all {
		r := b.Record
		if r.Producer.Upstream != nil && r.Producer.Upstream.RunID == run {
			jobs = append(jobs, r)
		}
	}
	return jobs, nil
}
