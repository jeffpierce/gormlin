package heartbeatruntime

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// releaseRestored settles an occurrence this process reconstructed from the
// schedule's saved record at load. Any wake it names belonged to the previous
// process, so there is no live item to stop and no history to read: the
// operator's explicit release works from the saved occurrence itself.
func (s *Service) releaseRestored(ctx context.Context, endpoint seam.SurfaceEndpoint, cmd seam.HeartbeatReleaseCommand, o seam.HeartbeatOccurrence, trace *releaseTrace) (seam.HeartbeatOccurrence, error) {
	if o.State != seam.HeartbeatOccurrenceHeld {
		return o, errors.New("heartbeat: restored occurrence is not held")
	}
	reason := "operator_restart_release"
	if o.Resolution == seam.HeartbeatResolutionFailed || o.Resolution == seam.HeartbeatResolutionCancelled {
		reason = "operator_terminal_release"
	}
	out, err := s.Store.ResolveOccurrence(ctx, endpoint.PrincipalID, seam.HeartbeatOccurrenceResolution{CommandID: cmd.CommandID, OccurrenceID: cmd.OccurrenceID, Resolution: seam.HeartbeatResolutionOperatorReleased, ReferenceID: cmd.CommandID, HoldReason: reason})
	if err != nil {
		trace.refused("restart_resolution_rejected", err)
		return o, err
	}
	trace.released("restored_occurrence", seam.HeartbeatResolutionOperatorReleased, cmd.CommandID, reason)
	return out, nil
}
