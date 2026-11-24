package goalruntime

import (
	"context"
	"log/slog"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// attachRuns fills each view's Runs with the goal's jobs: the Jobs runs
// recorded for it and its command job children, tagged or started by it,
// newest first and at most MaxGoalRuns. The current projection carries them
// too (the plan panel and the Board read it); a history page or selection
// catalog carries none. A failed list leaves that part out and logs the
// cause; goal state never depends on it.
func (r *Runtime) attachRuns(ctx context.Context, page *seam.GoalReadReply) {
	for i := range page.Goals {
		page.Goals[i].Runs = []seam.GoalRunRef{}
		if page.History != nil || page.Goals[i].HistoryOmitted && page.Projection != seam.GoalReadCurrent {
			continue
		}
		id := page.Goals[i].GoalID
		all, more := []seam.GoalRunRef{}, false
		if r.runs != nil {
			runs, runsMore, err := r.runs.ListGoalRuns(ctx, id, seam.MaxGoalRuns)
			if err != nil {
				slog.Warn("goal runs not listed", "module", "goals", "goal_id", id, "cause", err.Error(), "effect", "goal shown without its Jobs runs")
			} else {
				all, more = append(all, runs...), runsMore
			}
		}
		jobs, jobsMore, err := r.store.ChildJobRuns(ctx, id, seam.MaxGoalRuns)
		if err != nil {
			slog.Warn("goal command jobs not listed", "module", "goals", "goal_id", id, "cause", err.Error(), "effect", "goal shown without its command jobs")
		} else {
			all, more = append(all, jobs...), more || jobsMore
		}
		sort.SliceStable(all, func(a, b int) bool { return all[a].CreatedAt.After(all[b].CreatedAt) })
		if len(all) > seam.MaxGoalRuns {
			all, more = all[:seam.MaxGoalRuns], true
		}
		page.Goals[i].Runs, page.Goals[i].RunsMore = all, more
	}
}
