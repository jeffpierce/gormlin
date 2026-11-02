package conversation

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// lastUsedRouteModel returns the complete route-model selection the most
// recent accepted local-GUI send used, or nil.
func lastUsedRouteModel(ctx context.Context, principalID seam.OpaqueID, log *slog.Logger) (*seam.RouteModelIntent, error) {
	choice, err := lastLocalGUIRouteModel(ctx, principalID)
	if err != nil {
		return nil, err
	}
	if choice == nil {
		log.Debug("conversation.model_choice.last_used_none", "module", "conversation")
	}
	return choice, nil
}
