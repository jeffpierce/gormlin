package joboutput

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// beginOutputOwner excludes placement for this job without holding the shared
// placement mutex over output I/O. Register before re-reading the exact job
// attempt; registration alone is not evidence that the target exists.
func (s *Store) beginOutputOwner(ctx context.Context, target seam.JobTarget) (func(), error) {
	if s == nil || s.placement == nil || s.jobs == nil || s.rec == nil || s.files == nil {
		return nil, outputErr(seam.CodeJobInvalid, "job output storage is unavailable")
	}
	if !validTarget(target) {
		return nil, outputErr(seam.CodeJobInvalid, "output target is incomplete")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	finish, err := s.placement.BeginOwnerOperation(ctx, string(target.JobID))
	if err != nil {
		return nil, err
	}
	if _, err = s.jobs.Get(ctx, target); err != nil {
		finish()
		return nil, err
	}
	return finish, nil
}
