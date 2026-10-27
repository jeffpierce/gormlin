package alerts

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// deliveryState is one event's delivery on one channel in this process.
type deliveryState struct {
	State     string
	Attempts  int
	LastError string
	Created   string
	Delivered string
}

func deliveryKey(eventID string, channel seam.AlertChannel) string {
	return eventID + "\x00" + string(channel)
}

// PrimeDelivery marks every event that already exists at startup as skipped
// for the toast channel, so only events after this point notify.
func (s *Store) PrimeDelivery(ctx context.Context) error {
	return s.PrimeChannelDelivery(ctx, seam.AlertOSToast)
}

func (s *Store) DeliveryState(ctx context.Context, eventID string, channel seam.AlertChannel) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.deliveries[deliveryKey(eventID, channel)]
	if !ok {
		return "", false, nil
	}
	return d.State, true, nil
}

func (s *Store) PreferenceEnabled(ctx context.Context, kind seam.AlertEventKind, channel seam.AlertChannel) (bool, error) {
	prefs, err := s.Preferences(ctx)
	if err != nil {
		return false, err
	}
	for _, preference := range prefs {
		if preference.EventKind == kind && preference.Channel == channel {
			return preference.Enabled, nil
		}
	}
	return false, fmt.Errorf("alerts: preference missing")
}

func (s *Store) RecordDelivery(ctx context.Context, eventID string, channel seam.AlertChannel, state, lastError string) error {
	now := nowText()
	s.mu.Lock()
	defer s.mu.Unlock()
	key := deliveryKey(eventID, channel)
	d, ok := s.deliveries[key]
	if !ok {
		d = &deliveryState{Created: now}
		s.deliveries[key] = d
	}
	d.State, d.LastError = state, lastError
	if state == "failed" {
		d.Attempts++
	}
	if state == "delivered" {
		d.Delivered = now
	} else {
		d.Delivered = ""
	}
	s.log.Info("alerts delivery recorded", "module", "alerts", "event_id", eventID, "channel", channel, "state", state, "attempts", d.Attempts, "cause", lastError)
	return nil
}
