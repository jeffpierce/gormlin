package goals

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// JobReferences names every retained goal, hot or archived, whose child records
// still name jobID. The job lifecycle reads it after a delete, for its log line:
// a goal keeps its own record of a child job and lists one whose file is gone by
// id, so nothing here holds the delete.
func JobReferences(ctx context.Context, files *jobfiles.Store, jobID string) ([]string, error) {
	if files == nil {
		return nil, fmt.Errorf("goal work ownership is unavailable")
	}
	retained, err := files.ListRetainedStrict(KindGoal)
	if err != nil {
		return nil, fmt.Errorf("read retained goals: %w", err)
	}
	var out []string
	for _, job := range retained {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		g, err := decodeProcessGoal(job)
		if err != nil {
			return out, fmt.Errorf("read goal %s: %w", job.ID, err)
		}
		for _, child := range g.body.Children {
			if child.WorkOriginID == seam.OpaqueID(jobID) {
				out = append(out, job.ID)
				break
			}
		}
	}
	return out, nil
}
