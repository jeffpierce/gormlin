package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// GlobalWorkCounts reads a bounded host snapshot. Durable admission is kept
// as unresolved evidence; only current activity may promote it to live work.
func (s *Store) GlobalWorkCounts(ctx context.Context) (seam.GlobalWorkCounts, error) {
	candidates, err := s.readGlobalWorkCandidates(ctx)
	if err != nil {
		return seam.GlobalWorkCounts{}, err
	}
	activity := s.readGlobalWorkActivity(ctx, globalWorkAgentIDs(candidates))
	jobActivity, jobIssue := s.readCommandJobActivity(ctx)
	activity.checked["command_job_activity"] = true
	if jobIssue != nil {
		activity.issues = append(activity.issues, *jobIssue)
	}
	s.noteGlobalWorkDependencies(activity.issues, activity.checked)
	jobRunning, jobHolds, jobUnobserved, err := s.observeCommandJobs(ctx, jobActivity)
	if err != nil {
		return seam.GlobalWorkCounts{}, err
	}
	running, holds, unobserved, operations := s.observeDispatch(candidates, activity)
	dagHolds, err := s.readIndependentDAGHolds(ctx)
	if err != nil {
		return seam.GlobalWorkCounts{}, err
	}
	running += jobRunning
	holds += jobHolds + dagHolds
	unobserved += jobUnobserved
	s.logGlobalWorkObservation(len(candidates), running, holds, unobserved, jobUnobserved)
	return seam.GlobalWorkCounts{
		Running: running, Holds: holds, Unobserved: unobserved,
		AsOf: time.Now().UTC(), Scope: "host-active-work", Completeness: "active-only",
		Operations: operations, Issues: activity.issues,
	}, nil
}
