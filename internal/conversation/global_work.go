package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// GlobalWorkCounts answers from what this process already holds in memory:
// the operations the message owner is running or holding for every agent,
// the command jobs the job owner is running, and the held Jobs runs in the
// jobs home's in-process index. It reads no transcript or job file and does
// not qualify a dispatch it cannot see running: a record an earlier process
// left is settled at start by its owner, and a send between admission and
// acceptance is counted once it is accepted. It takes each owner's lock only
// for a map walk, so a send never waits on this read.
func (s *Store) GlobalWorkCounts(ctx context.Context) (seam.GlobalWorkCounts, error) {
	clock := startGlobalWorkClock(ctx)
	activity := s.readGlobalWorkActivity(ctx)
	clock.stage("agent activity")
	jobs, jobIssue := s.readCommandJobActivity(ctx)
	activity.checked["command_job_activity"] = true
	if jobIssue != nil {
		activity.issues = append(activity.issues, *jobIssue)
	}
	jobRunning, jobUnobserved := s.observeCommandJobs(jobs, jobIssue == nil)
	clock.stage("command jobs")
	dagHolds, dagIssue := s.readDAGHolds()
	activity.checked["dag_holds"] = true
	if dagIssue != nil {
		activity.issues = append(activity.issues, *dagIssue)
	}
	clock.stage("held Jobs runs")
	s.noteGlobalWorkDependencies(activity.issues, activity.checked)
	running, holds, unobserved, operations := observeActivity(activity)
	running += jobRunning
	holds += dagHolds
	unobserved += jobUnobserved
	s.logGlobalWorkObservation(len(operations), running, holds, unobserved, jobUnobserved)
	clock.finish(s.log)
	return seam.GlobalWorkCounts{
		Running: running, Holds: holds, Unobserved: unobserved,
		AsOf: time.Now().UTC(), Scope: "host-active-work", Completeness: "active-only",
		Operations: operations, Issues: activity.issues,
	}, nil
}
