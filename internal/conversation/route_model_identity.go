package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// The accepted observation, not an empty binding ID, identifies a v2 send.
func sameRouteModelIdentity(a, b *seam.RouteModelCoordinate) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return seam.EqualRouteModelCoordinates(a, b)
}
