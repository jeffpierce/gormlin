package seam

import "context"

const HeartbeatControlSchema = "gormlin.heartbeat.control.v1"

// HeartbeatPrepared is a host-qualified conversation target. A dispatch choice
// is supplied separately from the provider's observed route/model inventory.
type HeartbeatPrepared struct {
	Destination    ConversationCoordinate `json:"destination"`
	Binding        WorkBindingIntent      `json:"binding"`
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
	Create(context.Context, SurfaceEndpoint, HeartbeatScheduleCreate) (HeartbeatSchedule, bool, error)
	Update(context.Context, SurfaceEndpoint, HeartbeatScheduleUpdate) (HeartbeatSchedule, bool, error)
	List(context.Context, SurfaceEndpoint, string, int) (HeartbeatSchedulePage, error)
	Occurrences(context.Context, SurfaceEndpoint, OpaqueID, string, int) (HeartbeatOccurrencePage, error)
	Release(context.Context, SurfaceEndpoint, HeartbeatReleaseCommand) (HeartbeatOccurrence, bool, error)
}
