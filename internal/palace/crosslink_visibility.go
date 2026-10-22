package palace

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// crosslinkVisibleRows applies the current caller's visibility policy to an
// incident-row selection. It runs at response derivation, before paging and
// totals, and never changes the shared crosslink projection.
func crosslinkVisibleRows(ctx context.Context, rows []CrossDBEdge) ([]CrossDBEdge, int) {
	visible := make([]CrossDBEdge, 0, len(rows))
	hidden := 0
	for _, row := range rows {
		if !seam.PalaceVisible(ctx, row.SourceDB) || !seam.PalaceVisible(ctx, row.TargetDB) {
			hidden++
			continue
		}
		visible = append(visible, row)
	}
	return visible, hidden
}
