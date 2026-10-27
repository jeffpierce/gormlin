package conversation

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// loadLiveControlTx returns a copy of one in-process command, sql.ErrNoRows
// when it is unknown. The q parameter is unused (wave C removes it).
func loadLiveControlTx(_ context.Context, _ interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, actor seam.LiveControlActor, commandID seam.OpaqueID) (seam.LiveControlCommand, error) {
	f := processFlight
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.loadLiveLocked(actor, commandID)
}

// loadLiveLocked is loadLiveControlTx with f.mu held.
func (f *flightMemory) loadLiveLocked(actor seam.LiveControlActor, commandID seam.OpaqueID) (seam.LiveControlCommand, error) {
	rec, ok := f.live[commandID]
	if !ok {
		return seam.LiveControlCommand{}, sql.ErrNoRows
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
	if !boundedIdentity(string(actor.PrincipalID), 512) || !boundedIdentity(string(commandID), 512) {
		return seam.LiveControlCommand{}, admissionProtocol("live_control_identity", "The live-control lookup identity is invalid.")
	}
	if err := validateLiveControlActorReadTx(ctx, nil, actor); err != nil {
		return seam.LiveControlCommand{}, err
	}
	command, err := loadLiveControlTx(ctx, nil, actor, commandID)
	if errors.Is(err, sql.ErrNoRows) {
		return seam.LiveControlCommand{}, admissionProtocol("live_control_missing", "The live-control command was not found.")
	}
	if err != nil {
		return seam.LiveControlCommand{}, err
	}
	if command.OriginalActor.PrincipalID != actor.PrincipalID {
		return seam.LiveControlCommand{}, admissionProtocol("live_control_principal", "The live-control command belongs to another principal.")
	}
	return command, nil
}
