package message

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// explainBinding replaces a generic "binding is not active" admission refusal
// with the host's named cause when it has one (the account is disabled or
// removed, the route or model is switched off, or the route is unavailable
// with its own observed message). Any other runtime refusal keeps its text.
func (a *Authority) explainBinding(ctx context.Context, runtimeCause string, id seam.OpaqueID) *seam.TypedError {
	if a.explainMissingBinding == nil || id == "" || runtimeCause != "ERR-RUNTIME-BINDING-MISSING" {
		return nil
	}
	named := a.explainMissingBinding(ctx, id)
	if named != nil && a.log != nil {
		a.log.Warn("message: selected binding refused with a named cause", "module", "message", "decision_point", "route_selection",
			"model_binding_id", id, "runtime_cause", runtimeCause, "cause", named.UnderlyingCause.Type)
	}
	return named
}
