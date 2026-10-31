package conversation

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// loadLiveControl returns a copy of one in-process command, errNotFound
// when it is unknown.
func loadLiveControl(actor seam.LiveControlActor, commandID seam.OpaqueID) (seam.LiveControlCommand, error) {
	f := processFlight
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.loadLiveLocked(actor, commandID)
}

// loadLiveLocked is loadLiveControl with f.mu held.
func (f *flightMemory) loadLiveLocked(actor seam.LiveControlActor, commandID seam.OpaqueID) (seam.LiveControlCommand, error) {
	rec, ok := f.live[commandID]
	if !ok {
		return seam.LiveControlCommand{}, errNotFound
	}
	out := rec.cmd
	out.Actor = actor
	if out.Result != nil {
		copied := *out.Result
		out.Result = &copied
	}
	return out, nil
}

func (s *Store) Load(ctx context.Context, actor seam.LiveControlActor, commandID seam.OpaqueID) (seam.LiveControlCommand, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !boundedIdentity(string(commandID), 512) {
		return seam.LiveControlCommand{}, admissionProtocol("live_control_identity", "The live-control lookup identity is invalid.")
	}
	if err := validateLiveControlActorRead(ctx, actor); err != nil {
		return seam.LiveControlCommand{}, err
	}
	command, err := loadLiveControl(actor, commandID)
	if errors.Is(err, errNotFound) {
		return seam.LiveControlCommand{}, admissionProtocol("live_control_missing", "The live-control command was not found.")
	}
	if err != nil {
		return seam.LiveControlCommand{}, err
	}
	return command, nil
}
