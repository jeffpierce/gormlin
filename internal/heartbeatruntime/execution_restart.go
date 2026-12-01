package heartbeatruntime

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Service) observeRestartedExecution(ctx context.Context, o seam.HeartbeatOccurrence, exact bool, now time.Time) *seam.HeartbeatExecutionObservation {
	if !exact {
		return executionObservation("held", "restart_historical_provenance_unavailable", now)
	}
	wake, err := s.Conversations.ReadHistoricalTranscriptWakeSince(ctx, o.Destination, heartbeatInboxSourceRef(o), o.CreatedAt.Add(-conversation.HistoricalTranscriptWakeMargin))
	if err != nil {
		s.transcriptReadFailed(string(o.OccurrenceID), err)
		return executionObservation("observation_failed", "restart_transcript_read_failed", now)
	}
	s.transcriptRead.recovered(s.Logger, string(o.OccurrenceID))
	if wake == nil || wake.Result == nil {
		return executionObservation("held", "restart_operator_release_available", now)
	}
	state, ok := terminalExecution(wake.Result.Outcome)
	if !ok || wake.Result.ReceiptID == "" {
		return executionObservation("observation_failed", "restart_result_invalid", now)
	}
	reason := "restart_operator_release_available"
	if state == "completed" {
		reason = "restart_committed_result"
	}
	out := executionObservation(state, reason, now)
	out.OperationID, out.ReceiptID = wake.OperationID, wake.Result.ReceiptID
	return out
}
