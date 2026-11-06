package bridge

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Admin's "Default browser" row and the Browser stage's one-time offer read the
// OS's answer and ask for the change through these two routes.
const (
	SchemaDefaultBrowser       = seam.SchemaDefaultBrowser
	SchemaDefaultBrowserAction = seam.SchemaDefaultBrowserAction
)

// DefaultBrowser is the host's standing as the OS's browser.
type DefaultBrowser interface {
	// State reads the OS fresh; nothing is cached.
	State(ctx context.Context) seam.DefaultBrowserState
	// Act performs one operator action and returns the state read back after it.
	Act(ctx context.Context, action seam.DefaultBrowserAction) seam.DefaultBrowserState
}

func init() {
	schemaTable[KindQuery][SchemaDefaultBrowser] = struct{}{}
	schemaTable[KindCommand][SchemaDefaultBrowserAction] = struct{}{}
	schemaTable[KindReply][SchemaDefaultBrowser] = struct{}{}
	schemaTable[KindReply][SchemaDefaultBrowserAction] = struct{}{}
}

func (r *Router) routeDefaultBrowser(env Envelope, deps Deps, log *slog.Logger) {
	if deps.DefaultBrowser == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Default browser control is unavailable.", log)
		return
	}
	var action seam.DefaultBrowserAction
	lane := seam.LaneDiagnostic
	if env.SchemaVersion == SchemaDefaultBrowserAction {
		var command seam.DefaultBrowserActionCommand
		if env.Kind != KindCommand || json.Unmarshal(env.Payload, &command) != nil || !validDefaultBrowserAction(command.Action) {
			log.Warn("bridge: default browser action rejected", "correlation_id", env.CorrelationID, "cause", "invalid_action")
			r.replyError(env, seam.CodeProtocolUnqualified, "Default browser action must be make_default, offer_shown or offer_dismiss.", log)
			return
		}
		action, lane = command.Action, seam.LaneCommand
	}
	ok, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		var state seam.DefaultBrowserState
		if action == "" {
			state = deps.DefaultBrowser.State(ctx)
		} else {
			state = deps.DefaultBrowser.Act(ctx, action)
			log.Info("default browser action from Admin", "module", "bridge", "receipt", true,
				"correlation_id", env.CorrelationID, "action", string(action), "outcome", state.Outcome,
				"is_default", state.IsDefault, "cause", state.Cause)
		}
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, state)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func validDefaultBrowserAction(action seam.DefaultBrowserAction) bool {
	switch action {
	case seam.DefaultBrowserMakeDefault, seam.DefaultBrowserOfferShown, seam.DefaultBrowserOfferDismiss:
		return true
	}
	return false
}
