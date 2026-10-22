package alerts

import (
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func validPreference(kind seam.AlertEventKind, channel seam.AlertChannel) bool {
	for _, value := range seam.AlertEventKinds {
		if value == kind {
			for _, c := range seam.AlertChannels {
				if c == channel {
					return true
				}
			}
		}
	}
	return false
}
func preferenceError(kind seam.AlertEventKind, channel seam.AlertChannel) error {
	if !validPreference(kind, channel) {
		return fmt.Errorf("alerts: unsupported event/channel %q/%q", kind, channel)
	}
	return nil
}
