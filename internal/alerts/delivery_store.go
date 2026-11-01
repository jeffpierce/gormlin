package alerts

import (
	"context"
	"fmt"
	"time"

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

// PrimeDelivery loads the delivery home and marks every event that has no
// line for the toast channel as skipped at this startup, so only events after
// this point notify.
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

// RecordDelivery makes the outcome durable, then updates the view. A state and
// cause the pair already holds (a Discord notice waiting on the same cause)
// writes nothing. When the line cannot be written the view still moves, so a
// toast already shown is not shown again, and the error is returned.
func (s *Store) RecordDelivery(ctx context.Context, event seam.AlertEvent, channel seam.AlertChannel, state, lastError string) error {
	now := nowText()
	s.mu.Lock()
	defer s.mu.Unlock()
	key := deliveryKey(event.ID, channel)
	d, ok := s.deliveries[key]
	if ok && d.State == state && d.LastError == lastError {
		return nil
	}
	var writeErr error
	if s.homes != nil {
		writeErr = s.appendDeliveryLine(deliveryLine{EventID: event.ID, EventKind: event.EventKind, Channel: channel, State: state, Cause: lastError, At: time.Now().UTC()})
	}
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
	s.log.Debug("alerts delivery recorded", "module", "alerts", "event_id", event.ID, "channel", channel, "state", state, "attempts", d.Attempts, "cause", lastError)
	return writeErr
}
