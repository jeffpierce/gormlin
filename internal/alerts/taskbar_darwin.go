//go:build darwin && cgo

package alerts

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	badgeSinkName  = "macos_dock_tile"
	macReasonNoApp = "This process has no macOS application object, so it has no Dock icon."
)

// dockBadgeSender shows the waiting state on Gormlin's Dock icon with the same
// labels as the Windows taskbar overlay: nothing when idle, the waiting count,
// "!" when a ceiling stopped dispatch, "?" when the state was not observed.
type dockBadgeSender struct {
	closed atomic.Bool
}

func NewTaskbarBadgeSender(_ uintptr, _ <-chan struct{}, _ func() error, log *slog.Logger) TaskbarBadgeSender {
	macNotifications.start(log)
	return &dockBadgeSender{}
}

func (s *dockBadgeSender) Supported() bool { return macHasApp() && macNotifications.bundled.Load() }

func (s *dockBadgeSender) Available() bool {
	if s == nil || s.closed.Load() || !s.Supported() {
		return false
	}
	settings := macNotifications.current()
	return settings == nil || (settings.authorization != macAuthDenied && settings.badge != macSettingDisabled)
}

func (s *dockBadgeSender) Reason() string {
	if s == nil || s.closed.Load() {
		return "The Dock badge sender is closed."
	}
	if !macHasApp() {
		return macReasonNoApp
	}
	return macBadgeReason(macNotifications.current(), macNotifications.bundled.Load())
}

// Set always writes the label while NSApp exists, including clearing it. When
// the operator has notifications or badges off, macOS decides what the Dock
// shows; Available and Reason report that state (and observeSettings WARNs),
// but the label stays current so it is never stale when the setting returns.
func (s *dockBadgeSender) Set(ctx context.Context, observation seam.AlertBadgeObservation) error {
	if s == nil || s.closed.Load() {
		return errors.New("alerts: Dock badge sender is closed")
	}
	if !macHasApp() {
		return errors.New("alerts: " + macReasonNoApp)
	}
	label, err := dockBadgeLabel(observation)
	if err != nil {
		return err
	}
	return macNotifications.setBadge(ctx, label)
}

// Close clears the badge without waiting: the main loop may already be
// retiring, and a stale badge on a quit app is cleared by the Dock anyway.
func (s *dockBadgeSender) Close() {
	if s == nil || !s.closed.CompareAndSwap(false, true) {
		return
	}
	_ = macSetBadge("", macNotifications.sequence.Add(1))
}

func dockBadgeLabel(observation seam.AlertBadgeObservation) (string, error) {
	switch {
	case !observation.Observed:
		return "?", nil
	case observation.CeilingStopped:
		return "!", nil
	case observation.WaitingCount < 0:
		return "", errors.New("alerts: badge waiting count is negative")
	case observation.WaitingCount == 0:
		return "", nil
	default:
		return strconv.FormatInt(observation.WaitingCount, 10), nil
	}
}

func macBadgeReason(settings *macSettings, bundled bool) string {
	switch {
	case !bundled:
		return macReasonNotBundled
	case settings == nil:
		return "Waiting for macOS to report Gormlin's notification permission."
	case settings.authorization == macAuthDenied:
		return "Notifications for Gormlin are turned off in System Settings > Notifications > Gormlin, so macOS hides its Dock badge. Gormlin keeps the badge current, so it is right as soon as notifications are allowed again."
	case settings.badge == macSettingDisabled:
		return "Badge application icon is turned off for Gormlin in System Settings > Notifications > Gormlin, so macOS hides its Dock badge. Gormlin keeps the badge current, so it is right as soon as the setting is turned on."
	default:
		return "Current waiting state is shown on Gormlin's Dock icon."
	}
}
