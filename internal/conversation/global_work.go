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
	jobActivity := s.readCommandJobActivity(ctx)
	jobRunning, jobHolds, jobUncertain, err := s.observeCommandJobs(ctx, jobActivity)
	if err != nil {
		return seam.GlobalWorkCounts{}, err
	}
	running, holds, uncertain, operations := s.observeDispatch(candidates, activity)
	dagHolds, err := s.readIndependentDAGHolds(ctx)
	if err != nil {
		return seam.GlobalWorkCounts{}, err
	}
	running += jobRunning
	holds += jobHolds + dagHolds
	uncertain += jobUncertain
	s.logGlobalWorkObservation(len(candidates), running, holds, uncertain, jobUncertain)
	return seam.GlobalWorkCounts{
		Running: running, Holds: holds, Uncertain: uncertain,
		AsOf: time.Now().UTC(), Scope: "host-active-work", Completeness: "active-only",
		Operations: operations,
	}, nil
}
