package message

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.SourceModelStartWindowReader = (*Authority)(nil)

// startSize is the size of the start conversation's next request for one
// execution mode, or why it could not be counted. request is the projected
// request that was counted: the one part of it that depends on the listed
// model is the built-in guide, which shrinks on a small window, so at()
// resizes it for another window without reading the transcript again.
type startSize struct {
	tokens  int64
	cause   string
	request seam.DispatchRequest
}

// StartWindows answers, for each listed route model, whether the conversation
// "Open Gormlin" opens (the standing main) fits it before anything is sent:
// routeWindow, the rule Auto applies to its candidates, at the size of that
// conversation's next request as EstimateNextRequest counts it (the number the
// context meter shows). The transcript is read once per execution mode: the
// base prompt, tool definitions and history of that conversation do not depend
// on which listed model would answer. The built-in guide does (a small window
// carries a shorter form), so each model's size is that count with the guide
// form its own window selects. A size or window that cannot be resolved leaves
// the model Unknown, and unknown is never too small.
func (a *Authority) StartWindows(ctx context.Context, routes []seam.RouteModelIntent) []seam.SourceModelStartWindow {
	log := a.logWith("", "")
	out := make([]seam.SourceModelStartWindow, 0, len(routes))
	if len(routes) == 0 {
		return out
	}
	unknown := func(cause string, attrs ...any) []seam.SourceModelStartWindow {
		for _, route := range routes {
			out = append(out, seam.SourceModelStartWindow{VendorModelID: route.VendorModelID, Unknown: cause})
		}
		log.Info("message: start windows unknown", append([]any{"decision_point", "first_run_start_window",
			"effect", "no listed model is marked too small", "models", len(routes), "cause", cause}, attrs...)...)
		return out
	}
	if a.store == nil {
		return unknown("start_conversation_unavailable")
	}
	main, err := a.store.EnsureStandingMain(ctx)
	if err != nil || main.ConversationID == "" {
		return unknown("start_conversation_unavailable")
	}
	revision, general, err := a.readContextBudgetConfig(ctx)
	if err != nil || revision.String() == "" {
		return unknown("configuration_unavailable", "conversation_id", main.ConversationID)
	}
	in := a.readWindowSettings(ctx, seam.SurfaceEndpoint{}, main.ConversationID, main.StandingAgentID, revision, general, log)
	sizes := map[seam.ExecutionMode]startSize{}
	fits, tooSmall, unresolved := 0, 0, 0
	for _, route := range routes {
		// The window does not depend on the size, so resolve it first and size
		// the guide for it; Forces is asked at that size below.
		window := a.routeWindow(ctx, revision, general, in, route, 0)
		size, counted := sizes[route.ExecutionMode]
		if !counted {
			size = a.startSize(ctx, main.ConversationID, route, window.Tokens)
			sizes[route.ExecutionMode] = size
		}
		startTokens, guideAdjust := size.at(window.Tokens)
		row := seam.SourceModelStartWindow{VendorModelID: route.VendorModelID, StartTokens: startTokens, Unknown: size.cause}
		if size.cause == "" {
			w := a.routeWindow(ctx, revision, general, in, route, startTokens)
			row.WindowTokens, row.UsableTokens, row.WindowSource = w.Tokens, w.Usable, w.Source
			row.ForcesCompaction, row.Unknown = w.Forces, w.Unknown
		}
		switch {
		case row.ForcesCompaction:
			tooSmall++
		case row.Unknown != "":
			unresolved++
		default:
			fits++
		}
		logStartWindow(log, main.ConversationID, revision, row, size.tokens, guideAdjust)
		out = append(out, row)
	}
	log.Info("message: start windows", "decision_point", "first_run_start_window", "conversation_id", main.ConversationID,
		"config_revision", revision.String(), "models", len(routes), "fits", fits, "too_small", tooSmall, "unknown", unresolved)
	return out
}

// startSize counts the start conversation's next request on route, sized for
// window (0: the estimate resolves it).
func (a *Authority) startSize(ctx context.Context, conversationID seam.OpaqueID, route seam.RouteModelIntent, window int64) startSize {
	target := route
	var counted seam.DispatchRequest
	estimate, err := a.estimateNext(ctx, seam.ContextWindowTarget{ConversationID: conversationID, RouteModel: &target, WindowTokens: window}, &counted)
	if err == nil {
		return startSize{tokens: estimate.InputTokens, request: counted}
	}
	var unavailable seam.ContextRequestEstimateUnavailableError
	switch {
	case errors.As(err, &unavailable):
		return startSize{cause: string(unavailable.Reason)}
	case errors.Is(err, context.DeadlineExceeded):
		return startSize{cause: "estimate_timeout"}
	case errors.Is(err, context.Canceled):
		return startSize{cause: "estimate_cancelled"}
	}
	return startSize{cause: "estimate_unavailable"}
}

func logStartWindow(log *slog.Logger, conversationID seam.OpaqueID, revision seam.ConfigRevision, row seam.SourceModelStartWindow, countedTokens, guideAdjust int64) {
	log.Debug("message: start window", "decision_point", "first_run_start_window", "conversation_id", conversationID,
		"config_revision", revision.String(), "vendor_model_id", row.VendorModelID, "window_tokens", row.WindowTokens,
		"usable_tokens", row.UsableTokens, "start_tokens", row.StartTokens, "window_source", row.WindowSource,
		"forces_compaction", row.ForcesCompaction, "unknown", row.Unknown,
		"counted_tokens", countedTokens, "guide_adjust_tokens", guideAdjust)
}
