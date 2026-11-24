package goals

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// CommandChildren is every command job a retained goal holds as child work: job id to the goal that holds it
// and the attempt it recorded. Reading it is one pass over the retained goals, so a caller that checks many
// command jobs (the storage sweep deleting a day's worth of archived ones) reads it once, outside any lock,
// and hands it to a batch of checks through WithCommandChildren instead of each check scanning the whole retained
// inventory under the lifecycle lock. A goal can still tag an existing retained job as its child after the index
// was read (TagGoalChildJob), so an index is a view of one moment: the caller bounds how long it is used (the
// storage sweep reads a fresh one every few dozen deletions or few seconds), and the revision fence of the
// deletion (jobfiles.DeleteVerification) still rejects a link made while a deletion is being verified.
type CommandChildren map[string]CommandChild

// CommandChild is one goal's record of a command job.
type CommandChild struct {
	GoalID       string
	JobAttemptID seam.OpaqueID
}

type commandChildrenKey struct{}

// WithCommandChildren makes VerifyCommandJobDisposition read idx instead of scanning the retained goals.
func WithCommandChildren(ctx context.Context, idx CommandChildren) context.Context {
	return context.WithValue(ctx, commandChildrenKey{}, idx)
}

// BuildCommandChildren reads every retained goal, hot and archived, strictly: an unreadable goal is an error,
// never a goal with no children.
func BuildCommandChildren(ctx context.Context, files *jobfiles.Store) (CommandChildren, error) {
	if files == nil {
		return nil, fmt.Errorf("goal result ownership is unavailable")
	}
	retained, err := files.ListRetainedStrict(KindGoal)
	if err != nil {
		return nil, fmt.Errorf("read retained goal work: %w", err)
	}
	idx := CommandChildren{}
	for _, retainedGoal := range retained {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		g, err := decodeProcessGoal(retainedGoal)
		if err != nil {
			return nil, fmt.Errorf("read goal %s: %w", retainedGoal.ID, err)
		}
		for _, child := range g.body.Children {
			if child.Kind != childKindJob {
				continue
			}
			if prior, dup := idx[string(child.WorkOriginID)]; dup && prior.JobAttemptID != child.JobAttemptID {
				return nil, fmt.Errorf("goal %s has conflicting command-job ownership", retainedGoal.ID)
			}
			idx[string(child.WorkOriginID)] = CommandChild{GoalID: retainedGoal.ID, JobAttemptID: child.JobAttemptID}
		}
	}
	return idx, nil
}
