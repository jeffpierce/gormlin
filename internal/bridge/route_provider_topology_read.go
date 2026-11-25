package bridge

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// topologyReadAttempts bounds the host-side re-reads when configuration changes
// under a read. Each attempt takes a fresh config snapshot, so a second try
// normally returns the newer state.
const topologyReadAttempts = 3

// readTopologyCurrent returns the current provider topology. A read has nothing
// to be stale against: when configuration moves mid-read the host reads again and
// replies with the newer snapshot; the page is never asked to refresh. Each
// re-read is logged at INFO with the cause. Only a failure that persists through
// every attempt is returned.
func readTopologyCurrent(ctx context.Context, reader seam.ProviderAdminReader, operationID string, log *slog.Logger) (seam.ProviderTopology, error) {
	var view seam.ProviderTopology
	var err error
	for attempt := 1; attempt <= topologyReadAttempts; attempt++ {
		view, err = reader.ReadProviderTopology(ctx)
		if err == nil || typedCode(err, seam.CodeRouteUnavailable) != seam.CodeConfigStale || ctx.Err() != nil {
			return view, err
		}
		log.Info("provider topology re-read", "module", string(seam.ModuleBridge), "operation_id", operationID,
			"attempt", attempt, "of", topologyReadAttempts, "cause", topologyCause(err), "decision", "read_again_with_current_config")
	}
	return view, err
}
