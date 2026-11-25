package goals

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ChildHolds is which jobs a goal lists as its work: job id (a child agent's assignment or a command job) to the
// goal that lists it. The storage sweep reads it to leave alone the jobs of a goal that is still running and to keep
// the child jobs any goal still lists.
type ChildHolds map[string]string

// ActiveChildHolds is the children of every goal that is not completed or stopped (running, paused or blocked).
// It reads the goals the jobs home lists as unfinished, from its index, never the archive: an archived goal is finished.
// A goal that cannot be read is an error, never a goal with no children.
func ActiveChildHolds(ctx context.Context, files *jobfiles.Store) (ChildHolds, error) {
	if files == nil {
		return nil, fmt.Errorf("goal work ownership is unavailable")
	}
	goalJobs, err := files.ListUnfinished(KindGoal)
	if err != nil {
		return nil, fmt.Errorf("read unfinished goals: %w", err)
	}
	return childHolds(ctx, goalJobs, func(g *goal) bool {
		return g.body.State != seam.GoalCompleted && g.body.State != seam.GoalStopped
	})
}

// AllChildHolds is the children of every retained goal, hot and archived, finished or not.
func AllChildHolds(ctx context.Context, files *jobfiles.Store) (ChildHolds, error) {
	if files == nil {
		return nil, fmt.Errorf("goal work ownership is unavailable")
	}
	retained, err := files.ListRetainedStrict(KindGoal)
	if err != nil {
		return nil, fmt.Errorf("read retained goal work: %w", err)
	}
	return childHolds(ctx, retained, func(*goal) bool { return true })
}

func childHolds(ctx context.Context, goalJobs []jobfiles.Job, include func(*goal) bool) (ChildHolds, error) {
	holds := ChildHolds{}
	for _, job := range goalJobs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		g, err := decodeProcessGoal(job)
		if err != nil {
			return nil, fmt.Errorf("read goal %s: %w", job.ID, err)
		}
		if !include(g) {
			continue
		}
		for _, child := range g.body.Children {
			holds[string(child.WorkOriginID)] = job.ID
		}
	}
	return holds, nil
}
