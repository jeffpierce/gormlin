package joblifecycle

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// DeleteFinished is the storage sweep's delete of one finished job wherever it lies, active or archived: a finished
// command job is deleted, not archived (gormlin:199). It is the same delete as DeleteContext, with the same checks:
// a running or held job is refused, jobfiles refuses a live one or one that retains process resources, and the
// kind's own check runs in unattended mode (jobfiles.UnattendedDelete: a command whose result is still owed to its
// conversation is kept). Its per-job lines are DEBUG and it skips the goal references read, because a pass may
// delete thousands of jobs and the sweep writes one receipt for the pass.
func (s *Service) DeleteFinished(ctx context.Context, id, by string) error {
	if ctx == nil {
		return fmt.Errorf("job deletion requires a context")
	}
	return s.deleteContext(jobfiles.WithUnattendedDelete(ctx), id, by, nil, "", true)
}
