//go:build linux

package alerts

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const badgeSinkName = "linux-launcher"

// Unity's LauncherEntry signal is consumed by Unity and KDE Plasma launchers.
// Other desktops honestly expose no badge unless a compatible service is present.
type linuxBadgeSender struct {
	mu     sync.Mutex
	conn   *dbus.Conn
	reason string
	cause  string
	closed bool
	log    *slog.Logger
}

func NewTaskbarBadgeSender(_ uintptr, _ <-chan struct{}, _ func() error, log *slog.Logger) TaskbarBadgeSender {
	if log == nil {
		log = slog.Default()
	}
	return &linuxBadgeSender{log: log}
}

// Supported stays true: a launcher service that starts after Gormlin is picked
// up on the next update. While none runs, Available is false and the Alerts
// page says the badge is not available here.
func (s *linuxBadgeSender) Supported() bool { return true }
func (s *linuxBadgeSender) Reason() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reason != "" {
		return s.reason
	}
	return "The launcher shows how many things wait for you."
}

// Why the launcher badge cannot be shown, in the operator's words.
const (
	reasonNoBadgeBus     = "The launcher badge is not available in this session."
	reasonNoBadgeService = "This desktop has no launcher badge."
)

// noteUnavailable runs under mu. It keeps the operator's reason and logs the
// bus error once per change, at INFO: most desktops have no launcher badge.
func (s *linuxBadgeSender) noteUnavailable(reason string, err error) error {
	cause := err.Error()
	if reason != s.reason || cause != s.cause {
		s.log.Info("alerts Linux launcher badge unavailable", "module", "alerts", "receipt", true, "sink", badgeSinkName,
			"reason", reason, "cause", cause, "effect", "no launcher badge; the in-app badge still shows")
	}
	s.reason, s.cause = reason, cause
	return err
}
func (s *linuxBadgeSender) Available() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return s.prepare(ctx) == nil
}
func (s *linuxBadgeSender) prepare(ctx context.Context) error {
	if s.closed {
		return fmt.Errorf("alerts: launcher badge sender closed")
	}
	if s.conn == nil || !s.conn.Connected() {
		conn, err := dbus.ConnectSessionBus()
		if err != nil {
			return s.noteUnavailable(reasonNoBadgeBus, fmt.Errorf("%w: %v", errBadgeServiceAbsent, err))
		}
		s.conn = conn
	}
	for _, service := range []string{"com.canonical.Unity", "org.kde.plasmashell"} {
		var owned bool
		err := s.conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, service).Store(&owned)
		if err != nil {
			return s.noteUnavailable(reasonNoBadgeBus, err)
		}
		if owned {
			if s.reason != "" {
				s.log.Info("alerts Linux launcher badge available", "module", "alerts", "receipt", true, "sink", badgeSinkName, "service", service)
			}
			s.reason, s.cause = "", ""
			return nil
		}
	}
	return s.noteUnavailable(reasonNoBadgeService, fmt.Errorf("%w: no Unity or Plasma launcher service is running", errBadgeServiceAbsent))
}
func (s *linuxBadgeSender) Set(ctx context.Context, observation seam.AlertBadgeObservation) error {
	if !observation.Observed {
		return fmt.Errorf("alerts: badge state is not observed: %s", observation.Reason)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := s.prepare(ctx); err != nil {
		return err
	}
	return s.emit(observation)
}

// emit: a ceiling stop supersedes the count, because no number says dispatch
// has stopped. The launcher signal has no stop mark, so the count is hidden and
// the urgent flag raised, the nearest it allows.
func (s *linuxBadgeSender) emit(o seam.AlertBadgeObservation) error {
	return s.conn.Emit("/com/canonical/unity/launcherentry/gormlin", "com.canonical.Unity.LauncherEntry.Update", "application://gormlin.desktop", map[string]dbus.Variant{
		"count": dbus.MakeVariant(o.WaitingCount), "count-visible": dbus.MakeVariant(o.WaitingCount > 0 && !o.CeilingStopped), "urgent": dbus.MakeVariant(o.CeilingStopped),
	})
}
func (s *linuxBadgeSender) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	if s.conn != nil {
		_ = s.emit(seam.AlertBadgeObservation{Observed: true})
		s.conn.Close()
	}
}
