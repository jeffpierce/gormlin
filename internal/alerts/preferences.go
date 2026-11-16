package alerts

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// alertsSection is the "alerts" section of settings.json. Only choices the
// operator made are stored; everything else falls back to defaultEnabled.
type alertsSection struct {
	Preferences []preferenceRow `json:"preferences,omitempty"`
}

type preferenceRow struct {
	EventKind seam.AlertEventKind `json:"event_kind"`
	Channel   seam.AlertChannel   `json:"channel"`
	Enabled   bool                `json:"enabled"`
}

func (s *Store) readSection() (alertsSection, error) {
	var sec alertsSection
	if _, err := s.homes.Settings.Read("alerts", &sec); err != nil {
		return sec, fmt.Errorf("alerts: read alerts settings: %w", err)
	}
	return sec, nil
}

// readPreferences returns every offered kind/channel pair (validPreference),
// stored choices first and defaults for the rest. A pair it does not list has
// no delivery behind it, and the page shows no switch for it.
func (s *Store) readPreferences() ([]seam.AlertPreference, error) {
	sec, err := s.readSection()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	out := make([]seam.AlertPreference, 0, len(seam.AlertEventKinds)*len(seam.AlertChannels))
	for _, row := range sec.Preferences {
		if !definedPreference(row.EventKind, row.Channel) {
			s.log.Warn("alerts stored preference ignored: event kind no longer exists", "module", "alerts", "effect", "that stored preference has no effect", "cause", "event kind or channel is no longer defined", "event_kind", row.EventKind, "channel", row.Channel)
			continue
		}
		if !validPreference(row.EventKind, row.Channel) {
			// Kept in settings.json, not offered: the channel never carried this kind.
			s.log.Debug("alerts stored preference not offered", "module", "alerts", "decision", "omitted_from_view", "cause", "channel does not carry this event kind", "event_kind", row.EventKind, "channel", row.Channel)
			continue
		}
		out = append(out, seam.AlertPreference{EventKind: row.EventKind, Channel: row.Channel, Enabled: row.Enabled})
		seen[string(row.EventKind)+"/"+string(row.Channel)] = true
	}
	for _, kind := range seam.AlertEventKinds {
		for _, channel := range seam.AlertChannels {
			if validPreference(kind, channel) && !seen[string(kind)+"/"+string(channel)] {
				out = append(out, seam.AlertPreference{EventKind: kind, Channel: channel, Enabled: defaultEnabled(kind, channel)})
			}
		}
	}
	return out, nil
}

func (s *Store) writePreference(kind seam.AlertEventKind, channel seam.AlertChannel, enabled bool) error {
	sec, err := s.readSection()
	if err != nil {
		return err
	}
	found := false
	for i := range sec.Preferences {
		if sec.Preferences[i].EventKind == kind && sec.Preferences[i].Channel == channel {
			sec.Preferences[i].Enabled, found = enabled, true
		}
	}
	if !found {
		sec.Preferences = append(sec.Preferences, preferenceRow{EventKind: kind, Channel: channel, Enabled: enabled})
	}
	if err := s.homes.Settings.Write("alerts", sec); err != nil {
		return fmt.Errorf("alerts: write alerts settings: %w", err)
	}
	s.changed()
	return nil
}

func preferenceEnabled(preferences []seam.AlertPreference, kind seam.AlertEventKind, channel seam.AlertChannel) bool {
	for _, preference := range preferences {
		if preference.EventKind == kind && preference.Channel == channel {
			return preference.Enabled
		}
	}
	return false
}
