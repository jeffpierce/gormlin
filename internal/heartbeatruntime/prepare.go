package heartbeatruntime

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Service) Prepare(ctx context.Context, endpoint seam.SurfaceEndpoint, agent seam.OpaqueID) (Prepared, error) {
	var out Prepared
	if s == nil || s.Ledger == nil || s.Configuration == nil || s.Conversations == nil || endpoint.PrincipalID == "" || agent == "" {
		return out, errors.New("heartbeat: preparation authority is unavailable")
	}
	snapshot, err := s.Configuration.Read(ctx)
	if err != nil {
		return out, err
	}
	prepared, err := s.Configuration.PrepareStandingAgent(ctx, snapshot.Revision, agent)
	if err != nil {
		return out, err
	}
	if endpoint.PrincipalID != s.Endpoint.PrincipalID {
		return out, errors.New("heartbeat: endpoint principal mismatch")
	}
	if err = s.Conversations.ValidateEndpointTx(ctx, nil, endpoint); err != nil {
		return out, err
	}
	revision, err := s.currentRevision(ctx)
	if err != nil {
		return out, err
	}
	if revision != snapshot.Revision {
		return out, errors.New("heartbeat: configuration changed during preparation")
	}
	definition, err := s.Configuration.VerifyPreparedStandingAgentTx(ctx, nil, prepared)
	if err != nil {
		return out, err
	}
	if definition != nil && definition.StandingAgentID != agent {
		return out, errors.New("heartbeat: prepared standing agent does not match requested agent")
	}
	if definition != nil && !definition.Enabled {
		return out, errors.New("heartbeat: standing agent is disabled")
	}
	route, err := s.Conversations.ReadAgentRoute(ctx, agent)
	if err != nil {
		return out, err
	}
	coordinate, err := s.Conversations.ReadConversationCoordinateTx(ctx, nil, route.Target.ConversationID)
	if err != nil {
		return out, err
	}
	return Prepared{Destination: coordinate, ConfigRevision: revision}, nil
}

// PrepareExisting re-qualifies a saved schedule against the current head of
// that same conversation. It never consults a canonical Main route.
func (s *Service) PrepareExisting(ctx context.Context, endpoint seam.SurfaceEndpoint, scheduleID seam.OpaqueID) (Prepared, error) {
	var out Prepared
	if err := s.endpointAllowed(endpoint); err != nil {
		return out, err
	}
	schedule, err := s.Store.Read(ctx, endpoint.PrincipalID, scheduleID)
	if err != nil {
		return out, err
	}
	snapshot, err := s.Configuration.Read(ctx)
	if err != nil {
		return out, err
	}
	prepared, err := s.Configuration.PrepareStandingAgent(ctx, snapshot.Revision, schedule.StandingAgentID)
	if err != nil {
		return out, err
	}
	if err = s.Conversations.ValidateEndpointTx(ctx, nil, endpoint); err != nil {
		return out, err
	}
	current, err := s.Conversations.ReadConversationCoordinateTx(ctx, nil, schedule.Destination.ConversationID)
	if err != nil {
		return out, err
	}
	if current.StandingAgentID != schedule.StandingAgentID {
		return out, errors.New("heartbeat: saved conversation agent changed")
	}
	revision, err := s.currentRevision(ctx)
	if err != nil {
		return out, err
	}
	if revision != snapshot.Revision {
		return out, errors.New("heartbeat: configuration changed during preparation")
	}
	definition, err := s.Configuration.VerifyPreparedStandingAgentTx(ctx, nil, prepared)
	if err != nil || (definition != nil && !definition.Enabled) {
		if err == nil {
			err = errors.New("heartbeat: standing agent is disabled")
		}
		return out, err
	}
	if definition != nil && definition.StandingAgentID != schedule.StandingAgentID {
		return out, errors.New("heartbeat: prepared standing agent does not match saved schedule")
	}
	return Prepared{Destination: current, Binding: schedule.Binding, RouteModel: schedule.RouteModel, ConfigRevision: revision}, nil
}
