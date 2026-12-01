package heartbeatruntime

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// releaseRestarted never opens a dead process's wake handle. No live wake can
// acquire this identity: restarted is proven by the store's boot reconstruction.
func (s *Service) releaseRestarted(ctx context.Context, endpoint seam.SurfaceEndpoint, cmd seam.HeartbeatReleaseCommand, o seam.HeartbeatOccurrence, exact bool, trace *releaseTrace) (seam.HeartbeatOccurrence, error) {
	if o.State != seam.HeartbeatOccurrenceHeld {
		return o, errors.New("heartbeat: restarted occurrence is not held")
	}
	resolution, reference, reason := seam.HeartbeatResolutionOperatorReleased, cmd.CommandID, "operator_restart_release"
	if !exact {
		// Older settings cannot identify the original destination. Explicit release
		// acknowledges unknown prior effects, never certifies an unexecuted wake.
		reason = "operator_restart_release_historical_provenance_unavailable"
	} else {
		wake, err := s.Conversations.ReadHistoricalTranscriptWakeSince(ctx, o.Destination, heartbeatInboxSourceRef(o), o.CreatedAt.Add(-conversation.HistoricalTranscriptWakeMargin))
		if err != nil {
			s.transcriptReadFailed(string(o.OccurrenceID), err)
			return o, err
		}
		s.transcriptRead.recovered(s.Logger, string(o.OccurrenceID))
		if wake != nil && wake.Result != nil {
			if wake.Result.ReceiptID == "" {
				return o, errors.New("heartbeat: historical result has no receipt")
			}
			if err := s.Store.RememberRestartedWake(endpoint.PrincipalID, o.OccurrenceID, wake.WorkOriginID); err != nil {
				trace.refused("restart_transcript_identity_failed", err)
				return o, err
			}
			reference = wake.Result.ReceiptID
			switch wake.Result.Outcome {
			case seam.OutcomeCompleted:
				resolution, reason = seam.HeartbeatResolutionCompleted, "completed"
			case seam.OutcomeFailed, seam.OutcomeCancelled, seam.OutcomeHeld, seam.OutcomeInterrupted:
				reason = "operator_restart_terminal_release"
			default:
				return o, errors.New("heartbeat: historical result outcome is unrecognized")
			}
		}
	}
	out, err := s.Store.ResolveOccurrence(ctx, endpoint.PrincipalID, seam.HeartbeatOccurrenceResolution{CommandID: cmd.CommandID, OccurrenceID: cmd.OccurrenceID, Resolution: resolution, ReferenceID: reference, HoldReason: reason})
	if err != nil {
		trace.refused("restart_resolution_rejected", err)
		return o, err
	}
	trace.released("restarted_occurrence", resolution, reference, reason)
	return out, nil
}
