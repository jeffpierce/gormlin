package conversations

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func readMain(ctx context.Context, cfg Config, callID string, requested *seam.OpaqueID) (tools.ToolResult, error) {
	started := time.Now()
	exec := tools.ExecutionContextFrom(ctx)
	agent := exec.StandingAgentID
	if requested != nil {
		agent = *requested
	}
	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}
	log = log.With("module", "agents", "receipt", true, "action", "conversation_main",
		"operation_id", exec.OperationID, "tool_call_id", callID, "caller_standing_agent_id", exec.StandingAgentID,
		"standing_agent_id", agent)

	var route seam.StandingRoute
	var err error
	switch {
	case agent == "":
		err = mainUnavailable("agent_identity_missing", "Supply a standing_agent_id to read that agent's Main.")
	case cfg.Lifetime == nil || cfg.Lifetime.Err() != nil || cfg.Routes == nil:
		err = mainUnavailable("agent_route_reader_unavailable", "The host cannot read Main routes right now. Try again when the host is ready.")
	default:
		route, err = cfg.Routes.ReadAgentRoute(ctx, agent)
		if err == nil && route.Target.StandingAgentID != agent {
			err = mainUnavailable("agent_route_owner_mismatch", "The saved Main belongs to a different agent. Choose a conversation owned by this agent and use Make Main in Chat.")
		}
	}
	if err != nil {
		var failure seam.TypedError
		if !errors.As(err, &failure) {
			failure = mainUnavailable("agent_route_read_failed", "The Main route could not be read. Check the host logs for conversation errors.")
		}
		if failure.UnderlyingCause.Type == "agent_route_missing" {
			failure.Message = "This agent has no Main. To assign one, select one of its saved conversations in Chat and choose Make Main."
		}
		log.InfoContext(ctx, "conversation Main read", "outcome", "unavailable", "code", failure.Code,
			"cause", failure.UnderlyingCause.Type, "elapsed_ms", time.Since(started).Milliseconds())
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return tools.ToolResult{}, err
		}
		result, encodeErr := tools.JSONResult(failure)
		result.IsError = true
		return result, encodeErr
	}
	log.InfoContext(ctx, "conversation Main read", "outcome", "observed", "standing_route_id", route.RouteID,
		"route_revision", route.Revision, "conversation_id", route.Target.ConversationID, "head_id", route.Target.HeadID,
		"generation", route.Target.Generation, "elapsed_ms", time.Since(started).Milliseconds())
	return tools.JSONResult(route.Target)
}

func mainUnavailable(cause, message string) seam.TypedError {
	return seam.TypedError{Code: seam.CodeAgentUnavailable, Phase: seam.PhaseValidation, Retryability: seam.RetryAfterUserAction,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "internal/tools/conversations", Type: cause}}
}
