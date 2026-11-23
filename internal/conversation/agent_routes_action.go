package conversation

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// SelectAgentRoute makes the conversation the addressed agent's Main as the
// route and conversation are when the host applies it. The prime agent's
// route is set the same way Promote sets it. A settings save between the
// definition read and the write does not refuse the selection.
func (s *Store) SelectAgentRoute(ctx context.Context, cmd seam.SelectAgentRouteCommand) (result seam.AgentRouteMutation, err error) {
	defer func() {
		if err != nil {
			s.log.Warn("agent route selection refused", "module", "conversation", "command_id", cmd.CommandID, "standing_agent_id", cmd.StandingAgentID, "conversation_id", cmd.ConversationID, "cause", err.Error())
			return
		}
		s.log.Info("agent route selection observed", "module", "conversation", "command_id", result.CommandID, "standing_agent_id", cmd.StandingAgentID, "standing_route_id", result.AgentRoute.RouteID, "route_revision", result.AgentRoute.Revision, "conversation_id", result.AgentRoute.Target.ConversationID)
	}()
	if !boundedIdentity(string(cmd.StandingAgentID), 512) || !boundedIdentity(string(cmd.ConversationID), 512) {
		return result, catalogError(seam.CodeProtocolUnqualified, "agent_route_command_invalid", "The agent route selection is incomplete or invalid.")
	}
	prime := cmd.StandingAgentID == seam.OpaqueID(StandingAgentID)
	var preparedAgent *config.PreparedStandingAgent
	if !prime {
		if _, preparedAgent, err = s.prepareCurrentAgentDefinition(ctx, cmd.StandingAgentID); err != nil {
			return result, err
		}
	}
	hub.action.Lock()
	defer hub.action.Unlock()
	if !prime {
		snapshot, err := activeConfig(ctx)
		if err != nil {
			return result, err
		}
		if _, err = s.configResolveEnabledAgent(ctx, snapshot.Revision, cmd.StandingAgentID, preparedAgent); err != nil {
			return result, err
		}
	}
	if _, routeErr := agentRoute(ctx, cmd.StandingAgentID); routeErr != nil && !errors.Is(routeErr, errNotFound) {
		return result, routeErr
	}
	target, err := readCoordinate(ctx, cmd.ConversationID)
	if err != nil {
		return result, err
	}
	// Another agent's conversation cannot be this agent's Main: its turns would
	// run under the other agent's identity and history.
	if target.StandingAgentID != cmd.StandingAgentID {
		return result, catalogError(seam.CodeConversationMissing, "target_agent_mismatch", "The target conversation belongs to a different standing agent.")
	}
	hr, _, err := hub.setRoute(ctx, string(cmd.StandingAgentID), target.ConversationID)
	if err != nil {
		return result, err
	}
	current := seam.StandingRoute{RouteID: hr.id, RouteKey: string(hr.key), Revision: hr.revision, Target: target}
	result = seam.AgentRouteMutation{CommandID: cmd.CommandID, OperationID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(),
		ReceiptID: seam.NewOpaqueID(), Action: agentRouteAction, AgentRoute: current, CreatedAt: time.Now().UTC(),
		CatalogRevision: hub.catalogRevision()}
	return result, nil
}

func (s *Store) configResolveEnabledAgent(ctx context.Context, revision uint64, id seam.OpaqueID, prepared *config.PreparedStandingAgent) (*seam.StandingAgentDefinition, error) {
	definition, err := s.verifyAgentDefinition(ctx, revision, id, prepared)
	if err != nil {
		return nil, err
	}
	if definition == nil {
		return nil, catalogError(seam.CodeAgentUnavailable, "agent_unconfigured", "The standing-agent is not configured at the active revision.")
	}
	if !definition.Enabled {
		return definition, catalogError(seam.CodeAgentDisabled, "agent_disabled", "This standing-agent is disabled.")
	}
	return definition, nil
}
