package main

import (
	"github.com/jeffpierce/gormlin/internal/agentlifecycle"
	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/teams"
	toolschild "github.com/jeffpierce/gormlin/internal/tools/child"
	toolsconversations "github.com/jeffpierce/gormlin/internal/tools/conversations"
	toolsnotify "github.com/jeffpierce/gormlin/internal/tools/notify"
	toolsprovidermodels "github.com/jeffpierce/gormlin/internal/tools/providermodels"
	toolsstandingagent "github.com/jeffpierce/gormlin/internal/tools/standingagent"
	toolsteams "github.com/jeffpierce/gormlin/internal/tools/teams"
)

// registerConversationTools registers the agent tools that act on
// conversations, child agents, standing agents and provider models. It returns
// the standing-agent retire/restore service, which the Admin bridge route shares.
func (w *windowStartup) registerConversationTools(d windowDeps, authority *message.Authority, goalHost *goalruntime.Runtime,
	teamsInventory *modeldiscovery.Authority, palace *palacestore.Store, teamsHost *teams.Host, alerts toolsnotify.Alerts) *agentlifecycle.Service {
	lifecycle := &agentlifecycle.Service{Entries: palace, Turns: authority, Jobs: w.jobs, Log: w.log}
	w.registry.RegisterRich(toolschild.Definition(), toolschild.Handler(toolschild.Config{Lifetime: w.ctx, Store: w.store, Messages: authority, ReadConfig: d.configAuthority.Read,
		QualifyRouteModel: routeModelChoiceReader(d.configAuthority, w.providers.ModelDiscovery), GoalLinker: goalHost}))
	w.registry.RegisterRich(toolsprovidermodels.Definition(), providerModelsToolHandler(w.ctx, w.store, d.configAuthority, teamsInventory, w.log))
	w.registry.RegisterRich(toolsstandingagent.Definition(), toolsstandingagent.Handler(toolsstandingagent.Config{Lifetime: w.ctx, Agents: palace, Lifecycle: lifecycle, Log: w.log}))
	w.registry.RegisterRich(toolsconversations.Definition(), toolsconversations.Handler(toolsconversations.Config{Lifetime: w.ctx, Catalog: w.store, Archive: w.store}))
	w.registry.RegisterRich(toolsnotify.Definition(), toolsnotify.Handler(toolsnotify.Config{Lifetime: w.ctx, Alerts: alerts, Log: w.log}))
	w.registry.RegisterRich(toolsteams.Definition(), toolsteams.Handler(toolsteams.Config{Lifetime: w.ctx, Teams: teamsHost}))
	return lifecycle
}
