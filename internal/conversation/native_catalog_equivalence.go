package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// A tool refresh is pinned to its current provider target and host tool
// catalog. Model inventory is advisory, so a newer observation for the same
// exact route/model does not invalidate the prepared refresh.
func sameNativeCatalogSnapshot(a, b seam.NativeCatalogSnapshot) bool {
	return seam.EqualNativeCatalogSnapshot(a, b)
}

func sameNativeCatalogRouteCoordinate(a, b seam.RouteModelCoordinate) bool {
	return seam.EqualNativeCatalogRouteCoordinate(a, b)
}

func sameNativeCatalogModelSelection(a, b seam.RouteModelIntent) bool {
	return seam.SameRouteModelSelection(a, b)
}

func sameNativeCatalogRefreshRef(a, b seam.NativeCatalogRefreshRef) bool {
	return a.CommandID == b.CommandID && a.ReceiptID == b.ReceiptID &&
		a.SourceReceiptID == b.SourceReceiptID && a.SourceSessionID == b.SourceSessionID &&
		a.HeadID == b.HeadID && a.Generation == b.Generation &&
		sameNativeCatalogSnapshot(a.Snapshot, b.Snapshot)
}
