package message

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// logStandingInstructions records, once per ordinary turn, whether the request
// carries the built-in operating prompt and the standing-agent block, and why.
// It logs sizes and a cause only, never instruction text.
func logStandingInstructions(log *slog.Logger, req seam.DispatchRequest) {
	if log == nil || !log.Enabled(context.Background(), slog.LevelDebug) {
		return
	}
	bytes, cause := len(provider.RequestStandingInstructions(req)), "definition_present"
	switch {
	case req.AgentDefinition != nil:
	case req.Purpose != "":
		cause = "purpose_request"
	case bytes == 0:
		cause = "route_not_bound"
	default:
		cause = "no_agent_definition_ordinary_turn"
	}
	log.Debug("message: standing instructions for request", "decision_point", "standing_instructions",
		"purpose", req.Purpose, "definition_present", req.AgentDefinition != nil,
		"carried", bytes > 0, "instruction_bytes", bytes, "cause", cause)
}
