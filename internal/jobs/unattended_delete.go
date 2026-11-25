package jobs

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ErrResourcesRetained is why an unattended delete keeps a command job an operator resolved while its processes
// may still exist (seam.JobResourcesRetained): its file is the only record that names them.
var ErrResourcesRetained = errors.New("this command may still hold process resources")

// VerifyUnattendedDelete is the command job's own check on a delete no person asked for in that moment (the storage
// sweep deletes finished command jobs instead of archiving them, gormlin:199; jobfiles.UnattendedDelete). A timer
// never removes the only copy of a result or the only record of live processes: a job whose result is still owed to
// its conversation, or whose delivery cannot be shown, is kept (ErrResultOwed, with the reason); so is one that may
// still hold process resources (ErrResourcesRetained). A person's own delete is not asked (gormlin:189).
func (s *Store) VerifyUnattendedDelete(ctx context.Context, job jobfiles.Job) error {
	if !jobfiles.UnattendedDelete(ctx) {
		return nil
	}
	b, err := decodeBody(job, seam.JobTarget{})
	if err != nil {
		return fmt.Errorf("%w: its record could not be read: %w", ErrResultOwed, err)
	}
	if seam.JobResourcesRetained(b.Record) {
		return ErrResourcesRetained
	}
	owed, why, err := s.ResultOwed(ctx, job)
	switch {
	case err != nil:
		return fmt.Errorf("%w: its delivery could not be checked: %w", ErrResultOwed, err)
	case owed:
		return fmt.Errorf("%w: %s", ErrResultOwed, why)
	}
	return nil
}
