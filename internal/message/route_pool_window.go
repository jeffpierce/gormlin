package message

import (
	"context"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// windowSettings are the conversation's and the standing agent's inputs to a
// window check, read once per check: the conversation's window choice, the
// reply maximum and the agent's configured window.
type windowSettings struct {
	choice     string
	maxTokens  int64
	configured *int64
}

// readWindowSettings reads the window inputs for one conversation and agent.
// An unread choice falls back to the account switch and an unread agent to
// General's reply maximum, the same fallbacks dispatch applies.
func (a *Authority) readWindowSettings(ctx context.Context, endpoint seam.SurfaceEndpoint, conversationID seam.OpaqueID,
	agentID seam.OpaqueID, revision seam.ConfigRevision, general seam.GeneralSettings, log *slog.Logger) windowSettings {
	var out windowSettings
	var err error
	if out.choice, err = a.readWindowChoice(ctx, endpoint, conversationID); err != nil {
		log.Debug("routing: window choice unread, using the account switch", "conversation_id", conversationID, "cause", err.Error())
		out.choice = ""
	}
	var agent *seam.StandingAgentDefinition
	if a.standingAgents != nil {
		if agent, err = a.standingAgents.ResolveStandingAgent(ctx, revision, agentID); err != nil {
			log.Debug("routing: standing agent unread for window check", "standing_agent_id", agentID, "cause", err.Error())
			agent = nil
		}
	}
	if captured, err := seam.CaptureAcceptedModelRequestSettings(general, agent); err == nil && captured != nil {
		out.maxTokens, out.configured = captured.MaxTokens, captured.ContextWindowTokens
	} else {
		out.maxTokens = seam.CaptureModelRequestSettings(general).MaxTokens
	}
	return out
}

// routeWindow is the one rule for whether a request of size tokens fits one
// route model: how big its window is for THIS conversation and whether that
// request would make automatic compaction run. It is the same resolution
// dispatch uses (preparationWindow -> contextbudget.ResolveWindow) with the
// conversation's window choice over the account switch
// (seam.ResolveFullInputWindow), the standing agent's configured window, and
// the compaction policy's usable budget (Policy.ForWindow / AutoSummarize), so
// "forces compaction" is the exact test compaction itself applies. Auto's
// candidates and first run's model list both ask it. A window that cannot be
// resolved is Unknown, never too small.
func (a *Authority) routeWindow(ctx context.Context, revision seam.ConfigRevision, general seam.GeneralSettings,
	in windowSettings, route seam.RouteModelIntent, size int64) routing.CandidateWindow {
	if a.readRouteModelChoice == nil {
		return routing.CandidateWindow{Unknown: "route_model_reader_unavailable"}
	}
	coordinate, _, failure := a.readRouteModelChoice(ctx, revision, route)
	if failure != nil {
		return routing.CandidateWindow{Unknown: failure.UnderlyingCause.Type}
	}
	full, _ := seam.ResolveFullInputWindow(in.choice, general.FullInputWindowFor(route.AccountID))
	req := seam.DispatchRequest{RouteModel: &coordinate}
	resolved, _ := a.preparationWindow(ctx, req, in.configured, full)
	window := contextbudget.LimitWindow(resolved.Tokens, in.configured)
	policy := contextbudget.FromSettings(&general.ContextCompaction)
	budget := policy.ForWindow(window, in.maxTokens)
	return routing.CandidateWindow{Tokens: window, Usable: budget.UsableTokens, Source: resolved.Source,
		Forces: policy.AutoSummarize(budget, size)}
}

// candidateWindows answers routeWindow for each Auto candidate of this send.
func (a *Authority) candidateWindows(ctx context.Context, cmd *seam.SendCommand, revision seam.ConfigRevision,
	general seam.GeneralSettings, pool routing.Pool, log *slog.Logger) routing.WindowSource {
	var once sync.Once
	var in windowSettings
	load := func() {
		var endpoint seam.SurfaceEndpoint
		if cmd.Origin != nil {
			endpoint = cmd.Origin.Endpoint
		}
		in = a.readWindowSettings(ctx, endpoint, cmd.ConversationID, cmd.StandingAgentID, revision, general, log.With("pool", pool.Name))
	}
	return func(ctx context.Context, member int, size int64) routing.CandidateWindow {
		once.Do(load)
		return a.routeWindow(ctx, revision, general, in, pool.Members[member].Route, size)
	}
}
