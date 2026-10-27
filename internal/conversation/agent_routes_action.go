package conversation

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// SelectAgentRoute changes only the addressed non-prime route.
func (s *Store) SelectAgentRoute(ctx context.Context, cmd seam.SelectAgentRouteCommand) (result seam.AgentRouteMutation, err error) {
	defer func() {
		if err != nil {
			s.log.Warn("agent route selection refused", "module", "conversation", "command_id", cmd.CommandID, "standing_agent_id", cmd.StandingAgentID, "cause", err.Error())
			return
		}
		s.log.Info("agent route selection observed", "module", "conversation", "command_id", result.CommandID, "standing_agent_id", cmd.StandingAgentID, "standing_route_id", result.AgentRoute.RouteID, "route_revision", result.AgentRoute.Revision, "conversation_id", result.AgentRoute.Target.ConversationID)
	}()
	if cmd.StandingAgentID == "" || cmd.StandingAgentID == seam.OpaqueID(StandingAgentID) {
		return result, catalogError(seam.CodeAgentUnavailable, "prime_route_legacy", "The prime route uses the existing New/Promote actions.")
	}
	if cmd.ExpectedRouteRevision < 0 || cmd.ExpectedConversationGeneration < 0 ||
		!boundedIdentity(string(cmd.StandingAgentID), 512) || !boundedIdentity(string(cmd.ConversationID), 512) ||
		!boundedIdentity(string(cmd.ExpectedHeadID), 512) {
		return result, catalogError(seam.CodeProtocolUnqualified, "agent_route_command_invalid", "The agent route selection is incomplete or invalid.")
	}
	preparedRevision, preparedAgent, prepareErr := s.prepareCurrentAgentDefinition(ctx, cmd.StandingAgentID)
	if err = requireEndpointTx(ctx, nil, cmd.Endpoint); err != nil {
		return result, err
	}
	if prepareErr != nil {
		return result, prepareErr
	}
	hub.action.Lock()
	defer hub.action.Unlock()
	snapshot, err := activeConfigTx(ctx, nil)
	if err != nil {
		return result, err
	}
	if s.standingAuthority != nil && snapshot.Revision != preparedRevision {
		return result, catalogError(seam.CodeConfigStale, "agent_config_changed", "Agent configuration changed before route selection. Refresh and try again.")
	}
	definition, err := s.configResolveEnabledAgentTx(ctx, nil, snapshot.Revision, cmd.StandingAgentID, preparedAgent)
	if err != nil {
		return result, err
	}
	if definition == nil || !definition.Enabled {
		return result, catalogError(seam.CodeAgentDisabled, "agent_disabled", "This standing-agent is disabled or unconfigured.")
	}
	current, routeErr := agentRouteTx(ctx, nil, cmd.StandingAgentID)
	missing := errors.Is(routeErr, sql.ErrNoRows)
	if missing {
		if cmd.ExpectedRouteRevision != 0 {
			return result, catalogError(seam.CodeStandingRouteStale, "route_missing", "The standing-agent route is absent; refresh before selecting it.")
		}
	} else if routeErr != nil {
		return result, routeErr
	} else if current.Revision != cmd.ExpectedRouteRevision || cmd.ExpectedRouteRevision == 0 {
		return result, catalogError(seam.CodeStandingRouteStale, "route_revision_mismatch", "The standing-agent route changed; refresh it before selecting a target.")
	}
	target, err := coordinateTx(ctx, nil, cmd.ConversationID)
	if err != nil {
		return result, err
	}
	if target.StandingAgentID != cmd.StandingAgentID || target.HeadID != cmd.ExpectedHeadID || target.Generation != cmd.ExpectedConversationGeneration {
		return result, catalogError(seam.CodeGenerationStale, "agent_route_target_stale", "The selected conversation head changed; refresh before selecting it.")
	}
	hr, _, err := hub.setRoute(string(cmd.StandingAgentID), target.ConversationID)
	if err != nil {
		return result, err
	}
	current = seam.StandingRoute{RouteID: hr.id, RouteKey: string(hr.key), Revision: hr.revision, Target: target}
	result = seam.AgentRouteMutation{CommandID: cmd.CommandID, OperationID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(),
		ReceiptID: seam.NewOpaqueID(), Action: agentRouteAction, AgentRoute: current, CreatedAt: time.Now().UTC(),
		CatalogRevision: hub.catalogRevision()}
	return result, nil
}

func (s *Store) configResolveEnabledAgentTx(ctx context.Context, tx *ledger.WriteTx, revision uint64, id seam.OpaqueID, prepared *config.PreparedStandingAgent) (*seam.StandingAgentDefinition, error) {
	definition, err := s.verifyAgentDefinitionTx(ctx, tx, revision, id, prepared)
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
