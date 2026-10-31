package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/teams"
)

type teamsDirectory struct {
	config        *config.Authority
	conversations *conversation.Store
}

func (d *teamsDirectory) Snapshot(ctx context.Context) (teams.DirectorySnapshot, error) {
	if d == nil || d.config == nil || d.conversations == nil {
		return teams.DirectorySnapshot{}, fmt.Errorf("teams: directory authority unavailable")
	}
	var observed configuredAgentRoutes
	var err error
	for attempt := 0; attempt < 4; attempt++ {
		observed, err = readConfiguredAgentRoutes(ctx, d.config, d.conversations, true)
		if !errors.Is(err, errConfiguredAgentRoutesStale) {
			break
		}
	}
	if err != nil {
		if errors.Is(err, errConfiguredAgentRoutesStale) {
			return teams.DirectorySnapshot{}, fmt.Errorf("teams: configured agent directory changed continuously during read: %w", err)
		}
		return teams.DirectorySnapshot{}, err
	}
	// Both owners advance monotonically. Their sum invalidates a preview when
	// either config or a route/head changes, and remains exact in JSON numbers.
	if observed.catalogRevision < 1 || uint64(observed.catalogRevision) > (1<<53)-1 || observed.configRevision > (1<<53)-1-uint64(observed.catalogRevision) {
		return teams.DirectorySnapshot{}, fmt.Errorf("teams: directory revision is unavailable")
	}
	members := make([]teams.Member, 0, len(observed.definitions))
	observedAt := time.Now().UTC()
	for _, definition := range observed.definitions {
		member := teams.Member{StandingAgentID: string(definition.StandingAgentID), DisplayName: definition.DisplayName, DefinitionRevision: definition.Revision, Enabled: definition.Enabled, ObservedAt: observedAt}
		route, found := observed.routes[definition.StandingAgentID]
		main := route.Target
		if !found {
			member.Unavailable = observed.unavailable[definition.StandingAgentID]
			if member.Unavailable == "" {
				member.Unavailable = "no canonical conversation selected for this agent"
			}
		} else {
			target := &teams.DeliveryTarget{StandingAgentID: string(definition.StandingAgentID), ConversationID: string(main.ConversationID), HeadID: string(main.HeadID), Generation: main.Generation, ExpectedConfigRevision: observed.configRevision}
			member.Target = target
		}
		members = append(members, member)
	}
	return teams.DirectorySnapshot{Revision: observed.configRevision + uint64(observed.catalogRevision), ConfigRevision: observed.configRevision, Members: members}, nil
}

func composeTeamsAuthority(configAuthority *config.Authority, conversations *conversation.Store, l *homes.Homes, inventory *modeldiscovery.Authority, endpoint *seam.SurfaceEndpoint, log *slog.Logger) *teams.Host {
	log = log.With("module", string(seam.ModuleTeams))
	directory := &teamsDirectory{config: configAuthority, conversations: conversations}
	store := teams.NewStore(l, log)
	store.SetConversationStore(conversations)
	authority := teams.NewAuthority(store, directory, log)
	if inventory != nil {
		authority.SetRouteModelChoiceReader(routeModelChoiceReader(configAuthority, inventory))
	}
	return teams.NewHost(authority, func() seam.SurfaceEndpoint {
		if endpoint == nil {
			return seam.SurfaceEndpoint{}
		}
		return *endpoint
	})
}
