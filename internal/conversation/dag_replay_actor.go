package conversation

import (
	"context"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ValidateDAGReplayEndpoint authenticates the current delivery endpoint
// without consulting the mutable target or original attachment.
func (s *Store) ValidateDAGReplayEndpoint(ctx context.Context, endpoint seam.SurfaceEndpoint) error {
	if s == nil || ctx == nil {
		return admissionProtocol("dag_replay_endpoint", "The current host endpoint is unavailable.")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	live.mu.Lock()
	registered := live.endpoints[endpoint.EndpointID]
	valid := registered != nil && !registered.closed && !registered.closing && registered.endpoint == endpoint && endpoint.PrincipalID != ""
	live.mu.Unlock()
	if !valid {
		return admissionProtocol("dag_replay_endpoint", "The current host endpoint is unavailable or does not match.")
	}
	return nil
}

// ValidateDAGReplayActor qualifies the actual accepted tool caller before a
// retained result is disclosed. It never trusts a page-supplied identity.
func (s *Store) ValidateDAGReplayActor(ctx context.Context, actor seam.LiveControlActor, endpoint seam.SurfaceEndpoint) error {
	if actor.Endpoint != nil || actor.DAG != nil || actor.OperationID == "" || actor.ToolCallID == "" {
		return admissionProtocol("dag_replay_actor", "The accepted DAG tool caller is unavailable.")
	}
	accepted, origin, err := readAcceptedDispatch(ctx, actor.OperationID)
	if err != nil {
		return err
	}
	if err := requireToolStarted(ctx, actor.OperationID, actor.ToolCallID); err != nil {
		return err
	}
	principal := origin.Endpoint.PrincipalID
	if origin.Work != nil {
		principal = origin.Work.Producer.PrincipalID
	}
	if principal == "" || principal != endpoint.PrincipalID || actor.PrincipalID != principal || actor.StandingAgentID != accepted.StandingAgentID ||
		!reflect.DeepEqual(actor.ConfigRevision, accepted.ConfigRevision) || !reflect.DeepEqual(actor.Origin, origin) {
		return admissionProtocol("dag_replay_actor", "The accepted DAG tool caller does not match its original operation.")
	}
	return nil
}
