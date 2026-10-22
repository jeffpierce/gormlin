package heartbeat

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Schedule commands are idempotent across host-side qualification of a newer
// configuration. Volatile observation revisions are not a different edit.
func scheduleDigest(action string, value any) (string, []byte, error) {
	switch v := value.(type) {
	case seam.HeartbeatScheduleCreate:
		v.ExpectedConfigRevision = 0
		v.RouteModel = stableRouteIntent(v.RouteModel)
		return digest(action, v)
	case seam.HeartbeatScheduleUpdate:
		v.ExpectedConfigRevision = 0
		v.RouteModel = stableRouteIntent(v.RouteModel)
		return digest(action, v)
	default:
		return digest(action, value)
	}
}

func stableRouteIntent(choice *seam.RouteModelCoordinate) *seam.RouteModelCoordinate {
	if choice == nil {
		return nil
	}
	stable := *choice
	stable.ConfigurationRevision = 0
	stable.RouteGeneration = 0
	stable.CredentialGeneration = 0
	stable.ObservationID = ""
	stable.ObservationAt = time.Time{}
	stable.ObservationProvenance = ""
	return &stable
}
