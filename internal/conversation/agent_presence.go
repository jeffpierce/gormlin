package conversation

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	presenceRegisterAction = "agent-presence-register"
	presenceRenewAction    = "agent-presence-renew"
	presenceWithdrawAction = "agent-presence-withdraw"
	presenceDefaultLease   = int64(30)
	presenceMinLease       = int64(5)
	presenceMaxLease       = int64(300)
)

func validatePresenceLease(seconds int64) error {
	if seconds == 0 {
		return nil
	}
	if seconds < presenceMinLease || seconds > presenceMaxLease {
		return catalogError(seam.CodeProtocolUnqualified, "presence_lease_invalid", "The presence lease duration is outside the bounded host range.")
	}
	return nil
}

// currentPresenceRoute reads the agent's route as it is now; an agent with no
// route has no conversation to be present on.
func currentPresenceRoute(ctx context.Context, agentID seam.OpaqueID) (seam.StandingRoute, error) {
	current, err := agentRoute(ctx, agentID)
	if errors.Is(err, errNotFound) {
		return current, catalogError(seam.CodeAgentUnavailable, "presence_route_missing", "The standing-agent has no canonical route.")
	}
	return current, err
}

// RegisterAgentPresence records a host's lease on one standing agent's route
// as the route is when the host applies it. Leases live in this process only:
// a restart ends every registration.
func (s *Store) RegisterAgentPresence(ctx context.Context, cmd seam.AgentPresenceRegisterCommand) (out seam.AgentPresenceMutation, err error) {
	if cmd.StandingAgentID == "" {
		return out, catalogError(seam.CodeProtocolUnqualified, "presence_request_incomplete", "The presence registration names no standing agent.")
	}
	if err = validatePresenceLease(cmd.LeaseSeconds); err != nil {
		return out, err
	}
	if cmd.LeaseSeconds == 0 {
		cmd.LeaseSeconds = presenceDefaultLease
	}
	_, preparedAgent, prepareErr := s.prepareCurrentAgentDefinition(ctx, cmd.StandingAgentID)
	if prepareErr != nil {
		return out, prepareErr
	}
	hub.action.Lock()
	defer hub.action.Unlock()
	now := time.Now().UTC()
	snapshot, err := activeConfig(ctx)
	if err != nil {
		return out, err
	}
	if _, err = s.configResolveEnabledAgent(ctx, snapshot.Revision, cmd.StandingAgentID, preparedAgent); err != nil {
		return out, err
	}
	route, err := currentPresenceRoute(ctx, cmd.StandingAgentID)
	if err != nil {
		return out, err
	}
	view := seam.AgentPresenceView{RegistrationID: seam.NewOpaqueID(), StandingAgentID: cmd.StandingAgentID,
		RouteID: route.RouteID, RouteRevision: route.Revision, ConversationID: route.Target.ConversationID,
		HeadID: route.Target.HeadID, Generation: route.Target.Generation,
		Endpoint: cmd.Endpoint, LeaseRevision: 1, State: seam.PresenceRegistered,
		ExpiresAt: now.Add(time.Duration(cmd.LeaseSeconds) * time.Second), RenewedAt: now, ObservedAt: now}
	hub.putPresence(view)
	out = seam.AgentPresenceMutation{CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), Action: presenceRegisterAction, Registration: view, CreatedAt: now}
	s.log.Info("conversation: agent presence registered", "module", "conversation", "agent_id", cmd.StandingAgentID,
		"registration_id", view.RegistrationID, "endpoint_id", cmd.Endpoint.EndpointID, "route_id", route.RouteID,
		"route_revision", route.Revision, "conversation_id", route.Target.ConversationID, "config_revision", snapshot.Revision,
		"lease_seconds", cmd.LeaseSeconds)
	return out, nil
}

func (h *contextHub) putPresence(v seam.AgentPresenceView) {
	h.mu.Lock()
	h.presence[v.RegistrationID] = v
	h.mu.Unlock()
}

func (h *contextHub) activePresenceCount(endpoint seam.SurfaceEndpoint, now time.Time) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, v := range h.presence {
		if v.Endpoint == endpoint && v.State == seam.PresenceRegistered && v.ExpiresAt.After(now) {
			n++
		}
	}
	return n
}
