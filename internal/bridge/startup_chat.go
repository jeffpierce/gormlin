package bridge

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Snapshot the partial owners before a page can make requests. Early chat and
// other startup routes share one desktop endpoint and one admission lifetime.
func snapshotStartupChat(deps StartupDeps) StartupDeps {
	if deps.Chat == nil {
		return deps
	}
	chat := cloneDeps(*deps.Chat)
	if deps.Endpoint != nil {
		chat.Endpoint = deps.Endpoint
	}
	if deps.Lanes != nil {
		chat.Lanes = deps.Lanes
	}
	if chat.Endpoint != nil {
		endpoint := *chat.Endpoint
		chat.Endpoint = &endpoint
	}
	deps.Endpoint, deps.Lanes, deps.Chat = chat.Endpoint, chat.Lanes, &chat
	return deps
}

// Allow saved chat and its retained goal controls. The
// existing handlers validate every payload and stamp the trusted endpoint.
func startupChatRequest(env Envelope) bool {
	switch env.SchemaVersion {
	case SchemaConversationWindowState:
		return env.Kind == KindQuery || env.Kind == KindCommand
	case SchemaConversationResume, SchemaConversationDetach, SchemaConversationAck:
		return env.Kind == KindCommand
	case SchemaConversationHydrate, SchemaConversationHistory, SchemaConversationFrames, SchemaGoalsRead:
		return env.Kind == KindQuery
	case SchemaGoalsApply:
		var req seam.GoalsRequest
		return env.Kind == KindCommand && json.Unmarshal(env.Payload, &req) == nil && req.Command != nil &&
			(req.Command.Action == seam.GoalPause || req.Command.Action == seam.GoalStop)
	case seam.SchemaUIEvent:
		var event struct {
			Event string `json:"event"`
		}
		return env.Kind == KindCommand && json.Unmarshal(env.Payload, &event) == nil && event.Event == chatFirstPaintEvent
	default:
		return false
	}
}

func (s *StartupSession) routeStartupChat(env Envelope) {
	chat := *s.deps.Chat
	if chat.Lanes == nil || chat.Endpoint == nil {
		s.router.replyError(env, seam.CodeRouteUnavailable, "Startup chat is unavailable.", s.log)
		return
	}
	if env.SchemaVersion == seam.SchemaUIEvent {
		// Keep the same startup diagnostic wiring; add only the paint hook.
		chat = s.startupImmediateDeps()
		chat.ChatFirstPaint = s.deps.Chat.ChatFirstPaint
	}
	s.log.Info("startup chat request routed", "module", string(seam.ModuleBridge), "receipt", true,
		"correlation_id", env.CorrelationID, "schema_version", env.SchemaVersion, "kind", env.Kind,
		"endpoint_id", chat.Endpoint.EndpointID)
	s.router.handleEnvelope(env, chat)
}

func (s *StartupSession) startupImmediateDeps() Deps {
	return Deps{ProviderAdmin: s.deps.ProviderAdmin, HostDiagnostics: s.deps.HostDiagnostics,
		ComputerUse: s.deps.ComputerUse, WindowControl: s.deps.WindowControl,
		ShellFocusObservation: s.deps.ShellFocusObservation, ShellFocusDebugEnabled: s.deps.ShellFocusDebugEnabled,
		Endpoint: s.deps.Endpoint, Lanes: s.deps.Lanes, Log: s.log}
}
