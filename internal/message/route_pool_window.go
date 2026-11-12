package message

import (
	"context"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// candidateWindows answers, for each Auto candidate, how big its window is for
// THIS conversation and whether a request of the costed size would make
// automatic compaction run. It is the same resolution dispatch uses
// (preparationWindow -> contextbudget.ResolveWindow) with the conversation's
// window choice over the account switch (seam.ResolveFullInputWindow), the
// standing agent's configured window, and the compaction policy's usable
// budget (Policy.ForWindow / AutoSummarize) so "forces compaction" is the
// exact test compaction itself applies.
func (a *Authority) candidateWindows(ctx context.Context, cmd *seam.SendCommand, revision seam.ConfigRevision,
	general seam.GeneralSettings, pool routing.Pool, log *slog.Logger) routing.WindowSource {
	var once sync.Once
	var choice string
	var maxTokens int64
	var configured *int64
	load := func() {
		var endpoint seam.SurfaceEndpoint
		if cmd.Origin != nil {
			endpoint = cmd.Origin.Endpoint
		}
		var err error
		if choice, err = a.readWindowChoice(ctx, endpoint, cmd.ConversationID); err != nil {
			log.Debug("routing: window choice unread, using the account switch", "pool", pool.Name, "cause", err.Error())
			choice = ""
		}
		var agent *seam.StandingAgentDefinition
		if a.standingAgents != nil {
			if agent, err = a.standingAgents.ResolveStandingAgent(ctx, revision, cmd.StandingAgentID); err != nil {
				log.Debug("routing: standing agent unread for window check", "pool", pool.Name, "cause", err.Error())
				agent = nil
			}
		}
		if captured, err := seam.CaptureAcceptedModelRequestSettings(general, agent); err == nil && captured != nil {
			maxTokens, configured = captured.MaxTokens, captured.ContextWindowTokens
		} else {
			maxTokens = seam.CaptureModelRequestSettings(general).MaxTokens
		}
	}
	return func(ctx context.Context, member int, size int64) routing.CandidateWindow {
		once.Do(load)
		route := pool.Members[member].Route
		if a.readRouteModelChoice == nil {
			return routing.CandidateWindow{Unknown: "route_model_reader_unavailable"}
		}
		coordinate, _, failure := a.readRouteModelChoice(ctx, revision, route)
		if failure != nil {
			return routing.CandidateWindow{Unknown: failure.UnderlyingCause.Type}
		}
		full, _ := seam.ResolveFullInputWindow(choice, general.FullInputWindowFor(route.AccountID))
		req := seam.DispatchRequest{RouteModel: &coordinate}
		resolved, _ := a.preparationWindow(ctx, req, configured, full)
		window := contextbudget.LimitWindow(resolved.Tokens, configured)
		policy := contextbudget.FromSettings(&general.ContextCompaction)
		budget := policy.ForWindow(window, maxTokens)
		return routing.CandidateWindow{Tokens: window, Usable: budget.UsableTokens, Source: resolved.Source,
			Forces: policy.AutoSummarize(budget, size)}
	}
}
