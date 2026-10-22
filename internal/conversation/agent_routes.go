package conversation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const agentRouteAction = "agent-route-select"

func agentRouteTx(ctx context.Context, q catalogReader, id seam.OpaqueID) (seam.StandingRoute, error) {
	if id == "" || !boundedIdentity(string(id), 512) {
		return seam.StandingRoute{}, catalogError(seam.CodeAgentUnavailable, "agent_route_identity_invalid", "The standing-agent route identity is invalid.")
	}
	var route seam.StandingRoute
	var conversationID, owner seam.OpaqueID
	err := q.QueryRow(ctx, `SELECT standing_route_id,route_key,route_revision,conversation_id,standing_agent_id
		FROM standing_routes WHERE route_key=?`, string(id)).
		Scan(&route.RouteID, &route.RouteKey, &route.Revision, &conversationID, &owner)
	if err != nil {
		return route, err
	}
	route.Target, err = coordinateTx(ctx, q, conversationID)
	if err == nil && (route.RouteID == "" || route.Revision < 1 || route.Target.StandingAgentID != owner || owner != id || route.RouteKey != string(id)) {
		err = catalogError(seam.CodeAgentUnavailable, "agent_route_owner_mismatch", "The standing-agent route owner does not match its target.")
	}
	return route, err
}

// ReadAgentRoute resolves one exact route and its current head in one read
// snapshot. It never consults Main, GUI selection, recency or provider state.
func (s *Store) ReadAgentRoute(ctx context.Context, id seam.OpaqueID) (seam.StandingRoute, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.StandingRoute{}, err
	}
	defer tx.Close()
	route, err := agentRouteTx(ctx, tx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return seam.StandingRoute{}, catalogError(seam.CodeAgentUnavailable, "agent_route_missing", "The standing-agent has no canonical conversation route.")
	}
	return route, err
}

// ReadAgentRoutes reads bounded agent routes, heads and catalog revision from
// one snapshot so a Teams directory cannot mix generations from separate reads.
func (s *Store) ReadAgentRoutes(ctx context.Context, ids []seam.OpaqueID) (int64, map[seam.OpaqueID]seam.StandingRoute, map[seam.OpaqueID]string, error) {
	if len(ids) > 128 {
		return 0, nil, nil, catalogError(seam.CodeProtocolUnqualified, "agent_route_limit", "At most 128 standing-agent routes may be read at once.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return 0, nil, nil, err
	}
	defer tx.Close()
	revision, err := catalogRevisionTx(ctx, tx)
	if err != nil {
		return 0, nil, nil, err
	}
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
		route, routeErr := agentRouteTx(ctx, tx, id)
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

// The diagnostic is bounded to a code and cause type. SQL text and definition
// bodies never enter a directory response; the full error stays in the log.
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

func activeConfigTx(ctx context.Context, tx *ledger.WriteTx) (config.Snapshot, error) {
	var revision uint64
	if err := tx.QueryRow(ctx, `SELECT revision FROM configuration_active WHERE singleton=1`).Scan(&revision); err != nil {
		return config.Snapshot{}, err
	}
	return config.ReadRevisionTx(ctx, tx, revision)
}

func rootCandidatesTx(ctx context.Context, tx *ledger.WriteTx, id seam.OpaqueID) ([]seam.OpaqueID, error) {
	rows, err := tx.Query(ctx, `SELECT c.conversation_id FROM conversations c JOIN conversation_metadata m ON m.conversation_id=c.conversation_id
		WHERE c.standing_agent_id=? AND m.root_conversation_id=c.conversation_id AND m.parent_conversation_id IS NULL
		ORDER BY c.conversation_id`, string(id))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []seam.OpaqueID
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, seam.OpaqueID(id))
	}
	return ids, rows.Err()
}

// EnsureConfiguredAgentRoutes initializes only enabled, configured, non-prime
// agents with exactly one pre-existing root. Ambiguity is returned as data so
// one bad agent cannot block unrelated route initialization.
func (s *Store) EnsureConfiguredAgentRoutes(ctx context.Context) (out seam.AgentRouteEnsureReport, err error) {
	var preparedRevision uint64
	preparedAgents := make(map[string]*config.PreparedStandingAgent)
	prepareFailures := make(map[string]error)
	if s.standingAuthority != nil {
		snapshot, readErr := s.standingAuthority.Read(ctx)
		if readErr != nil {
			return out, readErr
		}
		preparedRevision = snapshot.Revision
		for id := range snapshot.Config.StandingAgentRevisions {
			if id == StandingAgentID {
				continue
			}
			preparedAgents[id], prepareFailures[id] = s.prepareAgentDefinition(ctx, preparedRevision, seam.OpaqueID(id))
		}
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	snapshot, err := activeConfigTx(ctx, tx)
	if err != nil {
		return out, err
	}
	if s.standingAuthority != nil && snapshot.Revision != preparedRevision {
		return out, catalogError(seam.CodeConfigStale, "agent_config_changed", "Agent configuration changed during route initialization.")
	}
	out.ConfigRevision = snapshot.Revision
	ids := make([]string, 0, len(snapshot.Config.StandingAgentRevisions))
	for id := range snapshot.Config.StandingAgentRevisions {
		if id != StandingAgentID {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	changed := false
	refuse := func(id seam.OpaqueID, cause string) {
		out.Unaddressable = append(out.Unaddressable, seam.AgentRouteDiagnostic{StandingAgentID: id, Reason: cause})
	}
	for _, rawID := range ids {
		id := seam.OpaqueID(rawID)
		if prepareFailures[rawID] != nil {
			refuse(id, agentRouteFailureReason(prepareFailures[rawID], "agent_definition_read_failed"))
			continue
		}
		definition, resolveErr := s.verifyAgentDefinitionTx(ctx, tx, snapshot.Revision, id, preparedAgents[rawID])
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
			s.log.Info("configured agent route not initialized", "module", "agents", "receipt", true,
				"standing_agent_id", id, "config_revision", snapshot.Revision, "cause", "agent_not_standing")
			continue
		}
		_, routeErr := agentRouteTx(ctx, tx, id)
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
		candidates, candidateErr := rootCandidatesTx(ctx, tx, id)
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
			coordinate, coordinateErr := coordinateTx(ctx, tx, candidates[0])
			if coordinateErr != nil {
				if err := ctx.Err(); err != nil {
					return out, err
				}
				refuse(id, agentRouteFailureReason(coordinateErr, "agent_root_read_failed"))
				continue
			}
			route := seam.StandingRoute{RouteID: seam.NewOpaqueID(), RouteKey: rawID, Revision: 1, Target: coordinate}
			if _, err = tx.Exec(ctx, `INSERT INTO standing_routes(standing_route_id,route_key,standing_agent_id,conversation_id,route_revision,created_at) VALUES(?,?,?,?,1,?)`, string(route.RouteID), rawID, rawID, string(coordinate.ConversationID), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
				if cause := ctx.Err(); cause != nil {
					return out, cause
				}
				refuse(id, agentRouteFailureReason(err, "agent_route_write_failed"))
				continue
			}
			out.Initialized = append(out.Initialized, route)
			changed = true
		default:
			out.Ambiguous = append(out.Ambiguous, seam.AgentRouteAmbiguity{StandingAgentID: id, ConversationIDs: candidates})
		}
	}
	if changed {
		if err = bumpCatalogRevisionTx(ctx, tx); err != nil {
			return out, err
		}
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}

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
	_, err = tx.Exec(ctx, `INSERT INTO standing_routes(standing_route_id,route_key,standing_agent_id,conversation_id,route_revision,created_at) VALUES(?,?,?,?,1,?)`, string(seam.NewOpaqueID()), string(coordinate.StandingAgentID), string(coordinate.StandingAgentID), string(coordinate.ConversationID), time.Now().UTC().Format(time.RFC3339Nano))
	return err
}
