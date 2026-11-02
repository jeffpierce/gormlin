package seam

import "context"

const HeartbeatControlSchema = "gormlin.heartbeat.control.v1"

// HeartbeatPrepared is a host-qualified conversation target. A dispatch choice
// is supplied separately from the provider's observed route/model inventory.
type HeartbeatPrepared struct {
	Destination    ConversationCoordinate `json:"destination"`
	Binding        WorkBindingIntent      `json:"binding,omitzero"`
	RouteModel     *RouteModelCoordinate  `json:"route_model,omitempty"`
	ConfigRevision uint64                 `json:"config_revision"`
}

type HeartbeatReleaseCommand struct {
	CommandID                  OpaqueID `json:"command_id"`
	OccurrenceID               OpaqueID `json:"occurrence_id"`
	ExpectedResolutionRevision int64    `json:"expected_resolution_revision"`
}

type HeartbeatControl interface {
	Prepare(context.Context, SurfaceEndpoint, OpaqueID) (HeartbeatPrepared, error)
	PrepareExisting(context.Context, SurfaceEndpoint, OpaqueID) (HeartbeatPrepared, error)
	Create(context.Context, SurfaceEndpoint, HeartbeatScheduleCreate) (HeartbeatSchedule, error)
	Update(context.Context, SurfaceEndpoint, HeartbeatScheduleUpdate) (HeartbeatSchedule, error)
	// Delete removes the schedule. An occurrence already admitted keeps running.
	Delete(context.Context, SurfaceEndpoint, HeartbeatScheduleDelete) error
	List(context.Context, SurfaceEndpoint, string, int) (HeartbeatSchedulePage, error)
	Occurrences(context.Context, SurfaceEndpoint, OpaqueID, string, int) (HeartbeatOccurrencePage, error)
	// PauseAll disables every enabled schedule and marks it paused_by=pause_all;
	// ResumeAll re-enables exactly those. Both are bounded by the saved schedule set.
	PauseAll(context.Context, SurfaceEndpoint) (HeartbeatBulkResult, error)
	ResumeAll(context.Context, SurfaceEndpoint) (HeartbeatBulkResult, error)
	Release(context.Context, SurfaceEndpoint, HeartbeatReleaseCommand) (HeartbeatOccurrence, error)
}
