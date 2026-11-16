package alerts

import (
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// definedPreference: the pair names an event kind and a channel that exist.
func definedPreference(kind seam.AlertEventKind, channel seam.AlertChannel) bool {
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

// validPreference: the pair is defined and its channel carries that kind, so a
// switch for it does what it says. The badge counts only what waits on the
// operator (badgeCounts); a badge switch for any other kind is not offered.
func validPreference(kind seam.AlertEventKind, channel seam.AlertChannel) bool {
	return definedPreference(kind, channel) && (channel != seam.AlertBadge || badgeCounts(kind))
}

func preferenceError(kind seam.AlertEventKind, channel seam.AlertChannel) error {
	if !definedPreference(kind, channel) {
		return fmt.Errorf("alerts: unsupported event/channel %q/%q", kind, channel)
	}
	if !validPreference(kind, channel) {
		return fmt.Errorf("alerts: the %q channel does not carry %q events", channel, kind)
	}
	return nil
}
