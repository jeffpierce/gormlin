package main

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var errConfiguredAgentRoutesStale = errors.New("configured agent routes changed during read")

// configuredAgentRoutes is one current definition and canonical-route read.
// Teams and host presence project different claims from these same facts.
type configuredAgentRoutes struct {
	configRevision  uint64
	catalogRevision int64
	definitions     []seam.StandingAgentDefinition
	routes          map[seam.OpaqueID]seam.StandingRoute
	unavailable     map[seam.OpaqueID]string
	refusals        map[seam.OpaqueID]string
	omittedRoutes   int
}

func configuredAgentFailureReason(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		if typed.UnderlyingCause.Type != "" {
			return fmt.Sprintf("%s:%s", typed.Code, typed.UnderlyingCause.Type)
		}
		return string(typed.Code)
	}
	return "agent_definition_read_failed"
}

func readConfiguredAgentRoutes(ctx context.Context, configuration *config.Authority, store *conversation.Store, includeDisabled bool) (configuredAgentRoutes, error) {
	if configuration == nil || store == nil {
		return configuredAgentRoutes{}, fmt.Errorf("configured agent route authority unavailable")
	}
	snapshot, err := configuration.Read(ctx)
	if err != nil {
		return configuredAgentRoutes{}, err
	}
	ids := make([]seam.OpaqueID, 0, len(snapshot.Config.StandingAgentRevisions))
	for id := range snapshot.Config.StandingAgentRevisions {
		ids = append(ids, seam.OpaqueID(id))
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	definitions := make([]seam.StandingAgentDefinition, 0, len(ids))
	refusals := make(map[seam.OpaqueID]string)
	for _, id := range ids {
		definition, resolveErr := configuration.ResolveStandingAgent(ctx, seam.ConfigRevisionInt(int64(snapshot.Revision)), id)
		if resolveErr != nil {
			if err := ctx.Err(); err != nil {
				return configuredAgentRoutes{}, err
			}
			refusals[id] = configuredAgentFailureReason(resolveErr)
			continue
		}
		if definition != nil {
			definitions = append(definitions, *definition)
		} else {
			refusals[id] = "definition_unavailable"
		}
	}
	// A nil definition is a legacy identity with no elected definition. Neither
	// Teams membership nor host presence may manufacture a configured agent.
	sort.Slice(definitions, func(i, j int) bool { return definitions[i].StandingAgentID < definitions[j].StandingAgentID })
	resolvedIDs := make([]seam.OpaqueID, 0, len(definitions))
	for _, definition := range definitions {
		// Teams can address configured agents directly. Host presence only
		// serves agents elected to run continuously.
		if includeDisabled || (definition.Enabled && definition.Standing) {
			resolvedIDs = append(resolvedIDs, definition.StandingAgentID)
		}
	}
	omitted := 0
	if len(resolvedIDs) > 128 {
		if includeDisabled {
			return configuredAgentRoutes{}, fmt.Errorf("configured agent route count %d exceeds 128", len(resolvedIDs))
		}
		omitted = len(resolvedIDs) - 128
		resolvedIDs = resolvedIDs[:128]
	}
	catalogRevision, routes, unavailable, err := store.ReadAgentRoutes(ctx, resolvedIDs)
	if err != nil {
		return configuredAgentRoutes{}, err
	}
	current, err := configuration.Read(ctx)
	if err != nil {
		return configuredAgentRoutes{}, err
	}
	if current.Revision != snapshot.Revision {
		return configuredAgentRoutes{}, errConfiguredAgentRoutesStale
	}
	return configuredAgentRoutes{configRevision: snapshot.Revision, catalogRevision: catalogRevision,
		definitions: definitions, routes: routes, unavailable: unavailable, refusals: refusals, omittedRoutes: omitted}, nil
}
