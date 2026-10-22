package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// StopChildWork accepts the actual scoped producer. The pre-admission receipt
// keeps its original invariant; admitted work uses the existing same-origin
// continuation fence and returns the latest accepted operation for cancellation.
func (s *Store) StopChildWork(ctx context.Context, producer *WorkProducer, command seam.ChildStopCommand) (seam.WorkerRosterStopReply, error) {
	preAdmission, err := s.StopUnadmittedChild(ctx, producer, command)
	if err != nil {
		return seam.WorkerRosterStopReply{}, err
	}
	if preAdmission.Disposition != "already_admitted" {
		return seam.WorkerRosterStopReply{Disposition: preAdmission.Disposition, Stop: preAdmission.Stop, Replayed: preAdmission.Replayed}, nil
	}
	// The original invocation returned above is historical. Re-read latest in
	// the stop writer so a concurrently admitted successor cannot escape Stop.
	stop, latest, replayed, err := s.recordWorkOperatorStop(ctx, producer, command.ChildWorkOriginID)
	if err != nil {
		return seam.WorkerRosterStopReply{}, err
	}
	if stop.StopID == "" {
		return seam.WorkerRosterStopReply{Disposition: "already_finished", Invocation: &latest}, nil
	}
	return seam.WorkerRosterStopReply{Disposition: "cancel_requested", WorkStop: &stop, Invocation: &latest, Replayed: replayed}, nil
}
