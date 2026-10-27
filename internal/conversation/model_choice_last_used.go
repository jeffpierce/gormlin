package conversation

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// lastUsedRouteModelTx returns the complete route-model selection the most
// recent accepted local-GUI send of this principal used, or nil.
func lastUsedRouteModelTx(ctx context.Context, _ *ledger.ReadTx, principalID seam.OpaqueID, log *slog.Logger) (*seam.RouteModelIntent, error) {
	choice, err := lastLocalGUIRouteModel(ctx, principalID)
	if err != nil {
		return nil, err
	}
	if choice == nil {
		log.Debug("conversation.model_choice.last_used_none", "module", "conversation", "principal_id", principalID)
	}
	return choice, nil
}
