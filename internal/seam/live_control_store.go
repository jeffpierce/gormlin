package seam

import (
	"context"
	"time"
)

const (
	LiveControlSchemaVersion = "gormlin.live-worker-control.v1"
	LiveControlMaxTextBytes  = 64 << 10
	LiveControlMaxHistory    = 128
)

// LiveControlTransition is a process-local observation of a control transition.
// History ends with the process; it is not a restart or replay guarantee.
// Payloads contain coordinates and outcomes only, not transcript or credentials.
type LiveControlTransition struct {
	TransitionID OpaqueID           `json:"transition_id"`
	CommandID    OpaqueID           `json:"command_id"`
	From         string             `json:"from"`
	To           string             `json:"to"`
	Kind         string             `json:"kind"`
	Target       LiveControlTarget  `json:"target"`
	Result       *LiveControlResult `json:"result,omitempty"`
	CreatedAt    time.Time          `json:"created_at"`
}

// LiveWorkerControl is the single host service consumed by GUI and AI ingress.
// Ingress stamps actor identity; serialized payloads supply only the expected target.
type LiveWorkerControl interface {
	QueryLiveControl(context.Context, LiveControlActor, OpaqueID) (LiveControlTarget, error)
	ControlLive(context.Context, LiveControlBegin) (LiveControlCommand, error)
	ReadLiveControl(context.Context, LiveControlActor, OpaqueID) (LiveControlCommand, error)
	LiveControlHistory(context.Context, LiveControlActor, LiveControlHistoryQuery) ([]LiveControlReceipt, error)
}
