package conversation

import (
	"context"
	"database/sql"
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

func presenceRouteSnapshot(ctx context.Context, cmd seam.AgentPresenceRegisterCommand) error {
	current, err := agentRouteTx(ctx, nil, cmd.StandingAgentID)
	if errors.Is(err, sql.ErrNoRows) {
		return catalogError(seam.CodeAgentUnavailable, "presence_route_missing", "The standing-agent has no canonical route.")
	}
	if err != nil {
		return err
	}
	if current.RouteID != cmd.RouteID || current.Revision != cmd.RouteRevision {
		return catalogError(seam.CodeStandingRouteStale, "presence_route_stale", "The canonical route changed before presence registration.")
	}
	if current.Target.ConversationID != cmd.ConversationID || current.Target.HeadID != cmd.HeadID || current.Target.Generation != cmd.Generation {
		return catalogError(seam.CodeGenerationStale, "presence_target_stale", "The canonical conversation head changed before presence registration.")
	}
	return nil
}

// RegisterAgentPresence records a host's lease on one standing agent's route.
// Leases live in this process only: a restart ends every registration.
func (s *Store) RegisterAgentPresence(ctx context.Context, cmd seam.AgentPresenceRegisterCommand) (out seam.AgentPresenceMutation, err error) {
	if cmd.StandingAgentID == "" || cmd.RouteID == "" || cmd.ConversationID == "" || cmd.HeadID == "" || cmd.RouteRevision < 1 || cmd.Generation < 0 {
		return out, catalogError(seam.CodeProtocolUnqualified, "presence_request_incomplete", "The presence route snapshot is incomplete.")
	}
	if err = validatePresenceLease(cmd.LeaseSeconds); err != nil {
		return out, err
	}
	if cmd.LeaseSeconds == 0 {
		cmd.LeaseSeconds = presenceDefaultLease
	}
	preparedRevision, preparedAgent, prepareErr := s.prepareCurrentAgentDefinition(ctx, cmd.StandingAgentID)
	if err = requireEndpointTx(ctx, nil, cmd.Endpoint); err != nil {
		return out, err
	}
	if prepareErr != nil {
		return out, prepareErr
	}
	hub.action.Lock()
	defer hub.action.Unlock()
	now := time.Now().UTC()
	if hub.activePresenceCount(cmd.Endpoint, now) >= 128 {
		return out, catalogError(seam.CodeProtocolUnqualified, "presence_assignment_limit", "This host endpoint already has the maximum 128 active agent assignments.")
	}
	snapshot, err := activeConfigTx(ctx, nil)
	if err != nil {
		return out, err
	}
	if s.standingAuthority != nil && snapshot.Revision != preparedRevision {
		return out, catalogError(seam.CodeConfigStale, "agent_config_changed", "Agent configuration changed before presence registration. Refresh and try again.")
	}
	if _, err = s.configResolveEnabledAgentTx(ctx, nil, snapshot.Revision, cmd.StandingAgentID, preparedAgent); err != nil {
		return out, err
	}
	if err = presenceRouteSnapshot(ctx, cmd); err != nil {
		return out, err
	}
	view := seam.AgentPresenceView{RegistrationID: seam.NewOpaqueID(), PrincipalID: cmd.Endpoint.PrincipalID, StandingAgentID: cmd.StandingAgentID,
		RouteID: cmd.RouteID, RouteRevision: cmd.RouteRevision, ConversationID: cmd.ConversationID, HeadID: cmd.HeadID, Generation: cmd.Generation,
		Endpoint: cmd.Endpoint, LeaseRevision: 1, State: seam.PresenceRegistered,
		ExpiresAt: now.Add(time.Duration(cmd.LeaseSeconds) * time.Second), RenewedAt: now, ObservedAt: now}
	hub.putPresence(view)
	out = seam.AgentPresenceMutation{CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), Action: presenceRegisterAction, Registration: view, CreatedAt: now}
	s.log.Info("conversation: agent presence registered", "module", "conversation", "agent_id", cmd.StandingAgentID,
		"registration_id", view.RegistrationID, "endpoint_id", cmd.Endpoint.EndpointID, "route_revision", cmd.RouteRevision,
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
