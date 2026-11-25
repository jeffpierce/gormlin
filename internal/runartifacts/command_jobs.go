package runartifacts

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/joboutput"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// commandJobs reads a run's command jobs from their job files and their
// output from jobs/command/<id>.log.
type commandJobs struct {
	*jobs.Store
	out *joboutput.Store
}

func (c commandJobs) Read(ctx context.Context, query seam.JobOutputQuery) (seam.JobOutputPage, error) {
	return c.out.Read(ctx, query)
}
