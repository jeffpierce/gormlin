package dagcontrol

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.DAGRunSummariesReader = (*Service)(nil)

func (s *Service) QueryDAGRunSummaries(ctx context.Context, q seam.DAGRunSummariesQuery) (seam.DAGRunSummariesPage, error) {
	page, err := s.cfg.Store.QueryRunSummaries(ctx, q.BeforeSequence, q.BeforeRunID)
	if err != nil {
		return seam.DAGRunSummariesPage{}, err
	}
	switch page.State {
	case jobfiles.DAGSummaryReady:
		return seam.DAGRunSummariesPage{State: seam.DAGRunSummariesReady, Runs: page.Runs,
			HasMore: page.HasMore, NextBeforeSequence: page.NextBeforeSequence, NextBeforeRunID: page.NextBeforeRunID}, nil
	case jobfiles.DAGSummaryLoading:
		return seam.DAGRunSummariesPage{State: seam.DAGRunSummariesLoading, Cause: page.Cause}, nil
	case jobfiles.DAGSummaryIncomplete:
		if q.BeforeRunID != "" {
			return seam.DAGRunSummariesPage{State: seam.DAGRunSummariesIncomplete, Cause: "projection_incomplete"}, nil
		}
		return s.runSummariesFromAuthority(ctx, q), nil
	default:
		return seam.DAGRunSummariesPage{State: seam.DAGRunSummariesIncomplete, Cause: "projection_state_unknown"}, nil
	}
}

// The previous list authority can still return usable runs if projection
// publication failed. Its registry can skip damaged records, so an empty
// fallback cannot establish an empty page. Only return its summary fields.
func (s *Service) runSummariesFromAuthority(ctx context.Context, q seam.DAGRunSummariesQuery) (out seam.DAGRunSummariesPage) {
	started := time.Now()
	out = seam.DAGRunSummariesPage{State: seam.DAGRunSummariesIncomplete, Cause: "projection_incomplete"}
	reason := "authority_unavailable"
	var queryError string
	defer func() {
		if recover() != nil {
			// The legacy projection assumes non-null tasks and attempts.
			reason = "authority_panicked"
		}
		log := s.cfg.Logger.Warn
		if out.AuthorityFallback {
			log = s.cfg.Logger.Debug
		}
		out.Cause = reason
		log("dag summary authority fallback", "module", "dag", "before_sequence", q.BeforeSequence,
			"cause", reason, "authority_error", queryError, "rows", len(out.Runs), "elapsed_ms", time.Since(started).Milliseconds())
	}()
	if ctx.Err() != nil {
		reason = "request_cancelled"
		return out
	}
	snapshot, err := s.cfg.Store.QueryDAG(ctx, seam.DAGQuery{
		Endpoint: q.Endpoint, BeforeSequence: q.BeforeSequence, Limit: 32, HoldLimit: 1,
	})
	if err != nil {
		reason = "authority_query_failed"
		queryError = cause(err)
		return out
	}
	if len(snapshot.Runs) == 0 {
		reason = "authority_empty"
		return out
	}
	previous := q.BeforeSequence
	for _, run := range snapshot.Runs {
		if run.Sequence <= 0 || (previous > 0 && run.Sequence >= previous) {
			reason = "authority_cursor_invalid"
			return out
		}
		previous = run.Sequence
	}
	reason = "projection_incomplete"
	return seam.DAGRunSummariesPage{State: seam.DAGRunSummariesReady, AuthorityFallback: true,
		Runs: snapshot.Runs, HasMore: snapshot.HasMore, NextBeforeSequence: snapshot.NextBeforeSequence}
}
