package message

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// withToolTiming puts the call's own start, finish and duration on the result
// RunToolLoop retains, so a saved row shows when this call ran (frames are
// in-process and gone after a restart). The registry result usually has no
// canonical form yet; canonicalRegistryResult builds the same one the retained
// event and the provider continuation would have built anyway. Handler-supplied
// timing wins: StampTiming only fills what is missing.
func withToolTiming(result tools.ToolResult, started time.Time, elapsed time.Duration) tools.ToolResult {
	canonical := canonicalRegistryResult(result)
	canonical.StampTiming(started, elapsed)
	result.Canonical = &canonical
	return result
}
