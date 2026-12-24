package conversation

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const agentRouteAction = "agent-route-select"

const agentRouteMissing = "agent_route_missing"

// agentRoute reads one standing agent's route; errNotFound means none was set.
func agentRoute(ctx context.Context, id seam.OpaqueID) (seam.StandingRoute, error) {
	if id == "" || !boundedIdentity(string(id), 512) {
		return seam.StandingRoute{}, catalogError(seam.CodeAgentUnavailable, "agent_route_identity_invalid", "The standing-agent route identity is invalid.")
	}
	route, err := standingRouteOf(ctx, string(id))
	return route, err
}

// ReadAgentRoute resolves one exact route and its current head. It never
// consults Main, GUI selection, recency or provider state.
func (s *Store) ReadAgentRoute(ctx context.Context, id seam.OpaqueID) (seam.StandingRoute, error) {
	route, err := agentRoute(ctx, id)
	if errors.Is(err, errNotFound) {
		return seam.StandingRoute{}, catalogError(seam.CodeAgentUnavailable, agentRouteMissing, "The standing-agent has no canonical conversation route.")
	}
	return route, err
}

// ReadAgentRoutes reads all requested agents under the catalog and transcript
// mutation owners so routes, committed heads and revision describe one snapshot.
func (s *Store) ReadAgentRoutes(ctx context.Context, ids []seam.OpaqueID) (int64, map[seam.OpaqueID]seam.StandingRoute, map[seam.OpaqueID]string, error) {
	hub.action.Lock()
	defer hub.action.Unlock()
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return 0, nil, nil, err
	}
	held, revision, unlock, err := lockRouteCommits(ctx, files, ids)
	if err != nil {
		return 0, nil, nil, err
	}
	defer unlock()
	routes := make(map[seam.OpaqueID]seam.StandingRoute, len(ids))
	unavailable := make(map[seam.OpaqueID]string)
	seen := make(map[seam.OpaqueID]struct{}, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return 0, nil, nil, err
		}
		if id == "" || !boundedIdentity(string(id), 512) {
			return 0, nil, nil, catalogError(seam.CodeProtocolUnqualified, "agent_route_identity_invalid", "The standing-agent route identity is invalid.")
		}
		if _, exists := seen[id]; exists {
			continue // a repeated identity is answered once
		}
		seen[id] = struct{}{}
		var route seam.StandingRoute
		var routeErr error
		if saved, exists := held[id]; exists {
			route = seam.StandingRoute{RouteID: saved.id, RouteKey: string(saved.key), Revision: saved.revision}
			route.Target, routeErr = readCoordinate(ctx, saved.conversation)
		} else {
			routeErr = errNotFound
		}
		if errors.Is(routeErr, errNotFound) {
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

// copyRoutes copies the named routes and the catalog revision under hub.mu.
// Some startup route writers do not take action; they still take hub.mu.
func copyRoutes(ids []seam.OpaqueID) (map[seam.OpaqueID]hubRoute, int64, error) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if err := hub.loadRoutesLocked(); err != nil {
		return nil, 0, err
	}
	held := make(map[seam.OpaqueID]hubRoute, len(ids))
	for _, id := range ids {
		if route := hub.routes[string(id)]; route != nil {
			held[id] = *route
		}
	}
	return held, hub.catalogRev, nil
}

// lockRouteCommits holds the commit lock of every conversation the named routes
// point at, so no commit of those conversations is between its head comparison
// and the catalog revision it publishes. The routes are copied once to learn
// which conversations to lock and again under the locks: a route that moved in
// between is copied and locked again. Only the conversations the routes name
// are held; a commit in any other conversation is not delayed. The locks are
// taken before hub.mu, the same order commitPairCore uses.
func lockRouteCommits(ctx context.Context, files *TranscriptFiles, ids []seam.OpaqueID) (map[seam.OpaqueID]hubRoute, int64, func(), error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, 0, nil, err
		}
		first, _, err := copyRoutes(ids)
		if err != nil {
			return nil, 0, nil, err
		}
		conversations := make([]string, 0, len(first))
		for _, route := range first {
			conversations = append(conversations, string(route.conversation))
		}
		unlock := files.lockCommits("read_agent_routes", conversations...)
		held, revision, err := copyRoutes(ids)
		if err == nil && sameRoutes(first, held) {
			return held, revision, unlock, nil
		}
		unlock()
		if err != nil {
			return nil, 0, nil, err
		}
	}
}

func sameRoutes(a, b map[seam.OpaqueID]hubRoute) bool {
	if len(a) != len(b) {
		return false
	}
	for id, route := range a {
		if other, ok := b[id]; !ok || other != route {
			return false
		}
	}
	return true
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
	snapshot, err := activeConfig(ctx)
	if err != nil {
		return out, err
	}
	out.ConfigRevision = snapshot.Revision
	preparedAgents := make(map[string]*config.PreparedStandingAgent)
	prepareFailures := make(map[string]error)
	listed, listRefusals, listErr := hub.standingAuthority().ListStandingAgents(ctx)
	if listErr != nil {
		return out, listErr
	}
	ids := make([]string, 0, len(listed)+len(listRefusals))
	add := func(raw seam.OpaqueID) {
		if id := string(raw); id != StandingAgentID {
			ids = append(ids, id)
			preparedAgents[id], prepareFailures[id] = s.prepareAgentDefinition(ctx, snapshot.Revision, raw)
		}
	}
	for _, definition := range listed {
		add(definition.StandingAgentID)
	}
	unreadable := make(map[seam.OpaqueID]bool, len(listRefusals))
	for _, refusal := range listRefusals {
		add(refusal.StandingAgentID)
		unreadable[refusal.StandingAgentID] = true
	}
	sort.Strings(ids)
	refuse := func(id seam.OpaqueID, cause string) {
		out.Unaddressable = append(out.Unaddressable, seam.AgentRouteDiagnostic{StandingAgentID: id, Reason: cause, DefinitionRefused: unreadable[id]})
	}
	for _, rawID := range ids {
		id := seam.OpaqueID(rawID)
		if prepareFailures[rawID] != nil {
			refuse(id, agentRouteFailureReason(prepareFailures[rawID], "agent_definition_read_failed"))
			continue
		}
		definition, resolveErr := s.verifyAgentDefinition(ctx, snapshot.Revision, id, preparedAgents[rawID])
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
		_, routeErr := agentRoute(ctx, id)
		if routeErr == nil {
			continue
		}
		if !errors.Is(routeErr, errNotFound) {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			refuse(id, agentRouteFailureReason(routeErr, "agent_route_read_failed"))
			continue
		}
		candidates, candidateErr := rootCandidates(ctx, id)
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
			coordinate, coordinateErr := readCoordinate(ctx, candidates[0])
			if coordinateErr != nil {
				if err := ctx.Err(); err != nil {
					return out, err
				}
				refuse(id, agentRouteFailureReason(coordinateErr, "agent_root_read_failed"))
				continue
			}
			hr, _, setErr := hub.setRoute(ctx, rawID, coordinate.ConversationID)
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

// ensureAgentRouteForConversation gives a non-prime agent its first route.
func ensureAgentRouteForConversation(ctx context.Context, coordinate seam.ConversationCoordinate) error {
	if coordinate.StandingAgentID == "" || coordinate.StandingAgentID == seam.OpaqueID(StandingAgentID) {
		return nil
	}
	_, err := agentRoute(ctx, coordinate.StandingAgentID)
	if err == nil {
		return nil
	}
	if !errors.Is(err, errNotFound) {
		return err
	}
	_, _, err = hub.setRoute(ctx, string(coordinate.StandingAgentID), coordinate.ConversationID)
	return err
}
