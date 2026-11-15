package jobs

import (
	"context"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// retainedBodies refuses an unreadable envelope/body rather than undercounting.
// Caller holds the command owner lock; placement has its own inner lock.
func (s *Store) retainedBodies() ([]body, error) {
	files, err := s.jobs.RetainedStrict(Kind)
	if err != nil {
		return nil, storeErr("read retained jobs", err)
	}
	out := make([]body, 0, len(files))
	for _, job := range files {
		b, err := decodeBody(job, seam.JobTarget{})
		if err != nil {
			return nil, fmt.Errorf("retained command %s: %w", job.ID, err)
		}
		if b.Record.JobAttemptID == "" {
			return nil, fmt.Errorf("retained command %s has no attempt identity", job.ID)
		}
		if c := b.Record.Output; c != nil {
			if c.JobTarget != b.Record.JobTarget || c.ReservedBytes < 0 || c.ReservedChunks < 0 || c.RetainedBytes < 0 || c.DurableThrough < 0 || c.DroppedBytes < 0 || c.ReservedBytes > seam.JobOutputPerJobBytes || c.ReservedChunks > seam.JobOutputPerJobChunks {
				return nil, fmt.Errorf("retained command %s output accounting is invalid", job.ID)
			}
		}
		out = append(out, b)
	}
	return out, nil
}

func (s *Store) RetainedOutputRecords(context.Context) ([]seam.JobRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	bodies, err := s.retainedBodies()
	if err != nil {
		return nil, err
	}
	out := make([]seam.JobRecord, 0, len(bodies))
	for _, b := range bodies {
		out = append(out, b.Record)
	}
	return out, nil
}

func (s *Store) OutputLogPath(target seam.JobTarget) (string, error) {
	return s.jobs.LogPath(string(target.JobID))
}

func (s *Store) loadRetained(target seam.JobTarget) (body, error) {
	job, _, err := s.jobs.ReadRetained(string(target.JobID))
	if jobfiles.IsMissing(err) {
		return body{}, jobErr(seam.CodeJobMissing, "job target was not found")
	}
	if err != nil {
		return body{}, storeErr("read retained job", err)
	}
	return decodeBody(job, target)
}

func (s *Store) WithOutputLog(target seam.JobTarget, read func(string) error) error {
	return s.jobs.WithLogPath(string(target.JobID), read)
}
