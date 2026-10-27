package conversation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const agentRouteAction = "agent-route-select"

// agentRouteTx reads one standing agent's route; sql.ErrNoRows means none was set.
func agentRouteTx(ctx context.Context, q catalogReader, id seam.OpaqueID) (seam.StandingRoute, error) {
	if id == "" || !boundedIdentity(string(id), 512) {
		return seam.StandingRoute{}, catalogError(seam.CodeAgentUnavailable, "agent_route_identity_invalid", "The standing-agent route identity is invalid.")
	}
	route, err := standingRouteOf(ctx, q, string(id))
	if err == nil && (route.RouteID == "" || route.Revision < 1 || route.Target.StandingAgentID != id || route.RouteKey != string(id)) {
		err = catalogError(seam.CodeAgentUnavailable, "agent_route_owner_mismatch", "The standing-agent route owner does not match its target.")
	}
	return route, err
}

// ReadAgentRoute resolves one exact route and its current head. It never
// consults Main, GUI selection, recency or provider state.
func (s *Store) ReadAgentRoute(ctx context.Context, id seam.OpaqueID) (seam.StandingRoute, error) {
	route, err := agentRouteTx(ctx, nil, id)
	if errors.Is(err, sql.ErrNoRows) {
		return seam.StandingRoute{}, catalogError(seam.CodeAgentUnavailable, "agent_route_missing", "The standing-agent has no canonical conversation route.")
	}
	return route, err
}

// ReadAgentRoutes reads bounded agent routes, heads and the catalog revision
// together so a Teams directory cannot mix generations from separate reads.
func (s *Store) ReadAgentRoutes(ctx context.Context, ids []seam.OpaqueID) (int64, map[seam.OpaqueID]seam.StandingRoute, map[seam.OpaqueID]string, error) {
	if len(ids) > 128 {
		return 0, nil, nil, catalogError(seam.CodeProtocolUnqualified, "agent_route_limit", "At most 128 standing-agent routes may be read at once.")
	}
	revision := hub.catalogRevision()
	routes := make(map[seam.OpaqueID]seam.StandingRoute, len(ids))
	unavailable := make(map[seam.OpaqueID]string)
	seen := make(map[seam.OpaqueID]struct{}, len(ids))
	for _, id := range ids {
		if id == "" || !boundedIdentity(string(id), 512) {
			return 0, nil, nil, catalogError(seam.CodeProtocolUnqualified, "agent_route_identity_invalid", "The standing-agent route identity is invalid.")
		}
		if _, exists := seen[id]; exists {
			return 0, nil, nil, catalogError(seam.CodeProtocolUnqualified, "agent_route_duplicate", "The standing-agent route list contains a duplicate identity.")
		}
		seen[id] = struct{}{}
		route, routeErr := agentRouteTx(ctx, nil, id)
		if errors.Is(routeErr, sql.ErrNoRows) {
			unavailable[id] = "agent_route_missing"
			continue
		}
		if routeErr != nil {
			if err := ctx.Err(); err != nil {
				return 0, nil, nil, err
			}
			unavailable[id] = agentRouteFailureReason(routeErr, "agent_route_read_failed")
			s.log.Debug("configured agent route read refused", "module", "agents", "standing_agent_id", id,
				"cause", unavailable[id], "error", routeErr.Error())
			continue
		}
		routes[id] = route
	}
	return revision, routes, unavailable, nil
}

// The diagnostic is bounded to a code and cause type. Definition bodies never
// enter a directory response; the full error stays in the log.
func agentRouteFailureReason(err error, fallback string) string {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		if typed.UnderlyingCause.Type != "" {
			return fmt.Sprintf("%s:%s", typed.Code, typed.UnderlyingCause.Type)
		}
		return string(typed.Code)
	}
	return fallback
}

// EnsureConfiguredAgentRoutes initializes only enabled, configured, non-prime
// agents with exactly one pre-existing root. Ambiguity is returned as data so
// one bad agent cannot block unrelated route initialization.
func (s *Store) EnsureConfiguredAgentRoutes(ctx context.Context) (out seam.AgentRouteEnsureReport, err error) {
	hub.action.Lock()
	defer hub.action.Unlock()
	snapshot, err := activeConfigTx(ctx, nil)
	if err != nil {
		return out, err
	}
	out.ConfigRevision = snapshot.Revision
	preparedAgents := make(map[string]*config.PreparedStandingAgent)
	prepareFailures := make(map[string]error)
	ids := make([]string, 0, len(snapshot.Config.StandingAgentRevisions))
	for id := range snapshot.Config.StandingAgentRevisions {
		if id != StandingAgentID {
			ids = append(ids, id)
			preparedAgents[id], prepareFailures[id] = s.prepareAgentDefinition(ctx, snapshot.Revision, seam.OpaqueID(id))
		}
	}
	sort.Strings(ids)
	refuse := func(id seam.OpaqueID, cause string) {
		out.Unaddressable = append(out.Unaddressable, seam.AgentRouteDiagnostic{StandingAgentID: id, Reason: cause})
	}
	for _, rawID := range ids {
		id := seam.OpaqueID(rawID)
		if prepareFailures[rawID] != nil {
			refuse(id, agentRouteFailureReason(prepareFailures[rawID], "agent_definition_read_failed"))
			continue
		}
		definition, resolveErr := s.verifyAgentDefinitionTx(ctx, nil, snapshot.Revision, id, preparedAgents[rawID])
		if resolveErr != nil {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			refuse(id, agentRouteFailureReason(resolveErr, "agent_definition_read_failed"))
			continue
		}
		if definition == nil {
			refuse(id, "definition_unavailable")
			continue
		}
		if !definition.Enabled {
			refuse(id, "agent_disabled")
			continue
		}
		if !definition.Standing {
			s.log.Info("configured agent route not initialized", "module", "agents",
				"standing_agent_id", id, "config_revision", snapshot.Revision, "cause", "agent_not_standing")
			continue
		}
		_, routeErr := agentRouteTx(ctx, nil, id)
		if routeErr == nil {
			continue
		}
		if !errors.Is(routeErr, sql.ErrNoRows) {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			refuse(id, agentRouteFailureReason(routeErr, "agent_route_read_failed"))
			continue
		}
		candidates, candidateErr := rootCandidatesTx(ctx, nil, id)
		if candidateErr != nil {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			refuse(id, agentRouteFailureReason(candidateErr, "agent_root_read_failed"))
			continue
		}
		switch len(candidates) {
		case 0:
			refuse(id, "no_canonical_root")
		case 1:
			coordinate, coordinateErr := coordinateTx(ctx, nil, candidates[0])
			if coordinateErr != nil {
				if err := ctx.Err(); err != nil {
					return out, err
				}
				refuse(id, agentRouteFailureReason(coordinateErr, "agent_root_read_failed"))
				continue
			}
			hr, _, setErr := hub.setRoute(rawID, coordinate.ConversationID)
			if setErr != nil {
				refuse(id, agentRouteFailureReason(setErr, "agent_route_write_failed"))
				continue
			}
			out.Initialized = append(out.Initialized, seam.StandingRoute{RouteID: hr.id, RouteKey: rawID, Revision: hr.revision, Target: coordinate})
		default:
			out.Ambiguous = append(out.Ambiguous, seam.AgentRouteAmbiguity{StandingAgentID: id, ConversationIDs: candidates})
		}
	}
	return out, nil
}

// ensureAgentRouteForConversationTx gives a non-prime agent its first route.
func ensureAgentRouteForConversationTx(ctx context.Context, tx *ledger.WriteTx, coordinate seam.ConversationCoordinate) error {
	if coordinate.StandingAgentID == "" || coordinate.StandingAgentID == seam.OpaqueID(StandingAgentID) {
		return nil
	}
	_, err := agentRouteTx(ctx, tx, coordinate.StandingAgentID)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, _, err = hub.setRoute(string(coordinate.StandingAgentID), coordinate.ConversationID)
	return err
}
