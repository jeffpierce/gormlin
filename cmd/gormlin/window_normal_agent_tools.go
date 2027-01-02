package main

import (
	"github.com/jeffpierce/gormlin/internal/agentlifecycle"
	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/teams"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolschild "github.com/jeffpierce/gormlin/internal/tools/child"
	toolsconversations "github.com/jeffpierce/gormlin/internal/tools/conversations"
	toolsnotify "github.com/jeffpierce/gormlin/internal/tools/notify"
	toolsprovidermodels "github.com/jeffpierce/gormlin/internal/tools/providermodels"
	toolsstandingagent "github.com/jeffpierce/gormlin/internal/tools/standingagent"
	toolsteams "github.com/jeffpierce/gormlin/internal/tools/teams"
)

// teamsToolReleased offers agents the teams tool. Off for 1.0 (project lead, 2026-11-03:
// Teams is moved out of 1.0, "proceed with hiding it again"); the Teams host,
// store and bridge routes still compose, so true restores the tool unchanged.
const teamsToolReleased = false

// registerConversationTools registers the agent tools that act on
// conversations, child agents, standing agents and provider models. It returns
// the standing-agent retire/restore service, which the Admin bridge route shares.
func (w *windowStartup) registerConversationTools(d windowDeps, authority *message.Authority, goalHost *goalruntime.Runtime,
	teamsInventory *modeldiscovery.Authority, palace *palacestore.Store, teamsHost *teams.Host, alerts toolsnotify.Alerts, questions *askuser.Service) *agentlifecycle.Service {
	lifecycle := &agentlifecycle.Service{Entries: palace, Turns: authority, Jobs: w.jobs, Log: w.log}
	childHandler := toolschild.Handler(toolschild.Config{Lifetime: w.ctx, Store: w.store, Messages: authority, ReadConfig: d.configAuthority.Read,
		QualifyRouteModel: routeModelChoiceReader(d.configAuthority, w.providers.ModelDiscovery), GoalLinker: goalHost})
	w.registry.MustMountFamily(tools.SpawnAgentFamily, tools.Member{Only: []string{"spawn"}, Fields: toolschild.SpawnFields, Text: toolschild.SpawnText, Def: toolschild.Definition(), Handler: childHandler})
	w.registry.MustMountFamily(tools.JobsFamily, tools.Member{Prefix: "spawn_", Only: []string{"status", "cancel"}, Fields: toolschild.StatusFields, Text: toolschild.StatusText, Def: toolschild.Definition(), Handler: childHandler})
	w.registry.MustMountFamily(tools.IntrospectFamily, tools.Member{Rename: map[string]string{"list": "list_models"}, Def: toolsprovidermodels.Definition(),
		Handler: providerModelsToolHandler(w.ctx, w.store, d.configAuthority, teamsInventory, w.log)})
	w.registry.MustMountFamily(tools.AgentsFamily, tools.Member{Def: toolsstandingagent.Definition(),
		Handler: toolsstandingagent.Handler(toolsstandingagent.Config{Lifetime: w.ctx, Agents: palace, Lifecycle: lifecycle, Log: w.log})})
	conversationHandler := toolsconversations.Handler(toolsconversations.Config{Lifetime: w.ctx, Catalog: w.store, Archive: w.store, Routes: w.store, Log: w.log})
	w.registry.MustMountFamily(tools.AgentsFamily, tools.Member{Prefix: "conversation_", Only: []string{"main"}, Fields: []string{"standing_agent_id"},
		Def: toolsconversations.Definition(), Handler: conversationHandler})
	w.registry.MustMountFamily(tools.AgentsFamily, tools.Member{Prefix: "conversation_", Only: []string{"list", "archived", "archive", "unarchive", "delete"},
		Fields: []string{"conversation_id", "cursor"}, Def: toolsconversations.Definition(), Handler: conversationHandler})
	w.registry.MustMountFamily(tools.AgentsFamily, toolsconversations.SetModelMember(w.store, routeModelChoiceReader(d.configAuthority, w.providers.ModelDiscovery), questions))
	w.registry.MustMountFamily(tools.AgentsFamily, toolsstandingagent.SandboxMember(palace, d.configAuthority))
	w.registry.MustMountFamily(tools.AgentsFamily, toolsconversations.MessageMainMember(w.ctx, w.store, alerts, w.log))
	w.registry.RegisterRich(toolsnotify.Definition(), toolsnotify.Handler(toolsnotify.Config{Lifetime: w.ctx, Alerts: alerts, Log: w.log}))
	if teamsToolReleased {
		w.registry.RegisterRich(toolsteams.Definition(), toolsteams.Handler(toolsteams.Config{Lifetime: w.ctx, Teams: teamsHost}))
	} else {
		w.log.Info("tool family not released", "module", "tools", "receipt", true, "family", toolsteams.ToolName, "reason", "post_1_0")
	}
	return lifecycle
}
