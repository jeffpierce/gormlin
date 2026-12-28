package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

func sameNativeCatalogModelSelection(a, b seam.RouteModelIntent) bool {
	return seam.SameRouteModelSelection(a, b)
}
