package message

import (
	"context"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// windowSettings are the conversation's and the standing agent's inputs to a
// window check, read once per check: the conversation's window choice and the agent's configured window.
type windowSettings struct {
	choice         string
	configured     *int64
	agent          *seam.StandingAgentDefinition
	prefixStanding int64 // Auto only; zero when the source guide is unknown
}

// readWindowSettings reads the window inputs for one conversation and agent.
// An unread choice falls back to the account switch.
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
	out.agent = agent
	if captured, err := seam.CaptureAcceptedModelRequestSettings(general, agent); err == nil && captured != nil {
		out.configured = captured.ContextWindowTokens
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
	var adjust int64
	if in.prefixStanding > 0 && coordinate.ExecutionMode == seam.ExecutionModeOrdinary {
		req.Binding, req.AgentDefinition = coordinate.BindingProjection(), in.agent
		adjust = standingTokensAt(req, window) - in.prefixStanding
	}
	policy := contextbudget.FromSettings(&general.ContextCompaction)
	budget := policy.ForWindow(window)
	return routing.CandidateWindow{Tokens: window, Usable: budget.UsableTokens, Source: resolved.Source,
		GuideAdjustTokens: adjust, Forces: policy.AutoSummarize(budget, size+adjust)}
}

// candidateWindows answers routeWindow for each Auto candidate of this send.
func (a *Authority) candidateWindows(ctx context.Context, cmd *seam.SendCommand, revision seam.ConfigRevision,
	general seam.GeneralSettings, pool routing.Pool, log *slog.Logger) routing.WindowSource {
	var once sync.Once
	var in windowSettings
	load := func(inputs routing.CostInputs) {
		var endpoint seam.SurfaceEndpoint
		if cmd.Origin != nil {
			endpoint = cmd.Origin.Endpoint
		}
		log = log.With("pool", pool.Name, "conversation_id", cmd.ConversationID, "prefix_source", inputs.PrefixSource,
			"config_revision", revision.String())
		if p := inputs.PrefixRequest; p != nil && p.Route != nil {
			log = log.With("source_model_id", p.Route.VendorModelID)
		}
		in = a.readWindowSettings(ctx, endpoint, cmd.ConversationID, cmd.StandingAgentID, revision, general, log)
		in.prefixStanding = a.autoPrefixStanding(ctx, inputs, in.agent, log)
	}
	return func(ctx context.Context, member int, inputs routing.CostInputs) routing.CandidateWindow {
		once.Do(func() { load(inputs) })
		route := pool.Members[member].Route
		w := a.routeWindow(ctx, revision, general, in, route, inputs.SizeTokens())
		if w.GuideAdjustTokens != 0 {
			log.Info("routing: auto candidate guide size adjusted", "receipt", true, "decision_point", "route_choice",
				"vendor_model_id", route.VendorModelID, "window_tokens", w.Tokens, "usable_tokens", w.Usable,
				"source_standing_tokens", in.prefixStanding, "candidate_standing_tokens", in.prefixStanding+w.GuideAdjustTokens,
				"pricing_size_tokens", inputs.SizeTokens(), "guide_adjust_tokens", w.GuideAdjustTokens,
				"projected_size_tokens", inputs.SizeTokens()+w.GuideAdjustTokens, "forces_compaction", w.Forces,
				"cause", "standing_guide_differs")
		}
		return w
	}
}

// autoPrefixStanding estimates only the standing portion of the counted input.
// The historical definition isn't recorded: use the same block on both sides
// so only the guide changes. Never discount the reply, pending message or tools.
func (a *Authority) autoPrefixStanding(ctx context.Context, inputs routing.CostInputs, agent *seam.StandingAgentDefinition, log *slog.Logger) int64 {
	p := inputs.PrefixRequest
	if p == nil || p.Route == nil || p.Route.ExecutionMode != seam.ExecutionModeOrdinary {
		log.Debug("routing: auto guide unchanged", "cause", "no_ordinary_prefix_route")
		return 0
	}
	req := seam.DispatchRequest{Binding: p.Route.BindingProjection(), RouteModel: p.Route, AgentDefinition: agent}
	window, source := p.WindowTokens, p.WindowSource
	if window <= 0 {
		// Older attempts may lack a window receipt. Resolve the source, not
		// the candidate, at the settings captured with that exact request.
		resolved, _ := a.preparationWindow(ctx, req, p.Configured, p.FullInputWindow)
		if resolved.Source == seam.ContextWindowSourceGormlinDefault {
			log.Debug("routing: auto guide unchanged", "cause", resolved.Reason)
			return 0
		}
		window, source = contextbudget.LimitWindow(resolved.Tokens, p.Configured), resolved.Source
	}
	_, guide := provider.StandingInstructionsForWindow(req, window)
	log.Debug("routing: auto prefix guide", "source_window_tokens", window,
		"window_source", source, "recorded", p.WindowTokens > 0, "variant", guide.Variant, "standing_tokens", guide.StandingTokens)
	// An estimate larger than the entire prefix cannot safely be taken
	// out of it: it would also spend tokens belonging to the new input.
	if guide.StandingTokens > inputs.PrefixTokens {
		log.Debug("routing: auto guide unchanged", "cause", "standing_estimate_exceeds_prefix", "prefix_tokens", inputs.PrefixTokens)
		return 0
	}
	return guide.StandingTokens
}
