package jobs

import (
	"sort"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// decodeAll decodes command job files into bodies, oldest first. A file that
// cannot be decoded is logged once per cause and skipped.
func (s *Store) decodeAll(files []jobfiles.Job) []body {
	out := make([]body, 0, len(files))
	for _, job := range files {
		b, err := decodeBody(job, seam.JobTarget{})
		if err != nil {
			s.skipUnreadable(job.ID, err)
			continue
		}
		out = append(out, b)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Record, out[j].Record
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.Before(b.CreatedAt)
		}
		return a.JobID < b.JobID
	})
	return out
}

func (s *Store) skipUnreadable(id string, err error) {
	if prior, seen := s.skipped.Swap(id, err.Error()); seen && prior == err.Error() {
		s.log.Debug("command job file still skipped", "job_id", id, "error", err.Error())
		return
	}
	s.log.Error("command job file skipped", "job_id", id, "decision", "skip", "error", err.Error(), "effect", "job hidden from Jobs until the file is fixed")
}

// activeBodies returns the command jobs that may not have ended, oldest first:
// the unfinished ones (jobfiles.ListUnfinished: the jobs active set, each read
// whole by id, until the full index exists). The
// startup recovery pass uses it, so the boot does not read every command job
// file (the jobs folder holds thousands of finished ones). A job's envelope is
// derived from its record (jobFromBody): a record that has not ended is
// running, and one that ended is done, failed, cancelled or interrupted, so
// the set holds every record that has not ended, and the caller keeps only
// those whose record says so.
func (s *Store) activeBodies() ([]body, error) {
	files, err := s.jobs.ListUnfinished(Kind)
	if err != nil {
		return nil, storeErr("list active job files", err)
	}
	return s.decodeAll(files), nil
}
