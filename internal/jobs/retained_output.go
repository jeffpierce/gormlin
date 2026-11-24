package jobs

import (
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) OutputLogPath(target seam.JobTarget) (string, error) {
	return s.jobs.LogPath(string(target.JobID))
}

func (s *Store) loadRetained(target seam.JobTarget) (body, error) {
	job, archived, err := s.jobs.ReadRetained(string(target.JobID))
	if jobfiles.IsMissing(err) {
		return body{}, jobErr(seam.CodeJobMissing, "job target was not found")
	}
	if err != nil {
		return body{}, storeErr("read retained job", err)
	}
	b, err := decodeBody(job, target)
	b.archivedHome = archived
	return b, err
}

func (s *Store) WithOutputLog(target seam.JobTarget, read func(string) error) error {
	return s.jobs.WithLogPath(string(target.JobID), read)
}
