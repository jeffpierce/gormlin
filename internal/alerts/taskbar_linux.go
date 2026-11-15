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
	closed bool
}

func NewTaskbarBadgeSender(uintptr, <-chan struct{}, func() error, *slog.Logger) TaskbarBadgeSender {
	return &linuxBadgeSender{}
}
func (s *linuxBadgeSender) Supported() bool { return true }
func (s *linuxBadgeSender) Reason() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reason != "" {
		return s.reason
	}
	return "The desktop launcher accepts Gormlin's waiting count and ceiling attention state."
}
func (s *linuxBadgeSender) Available() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return s.prepare(ctx) == nil
}
func (s *linuxBadgeSender) prepare(ctx context.Context) error {
	fail := func(err error) error { s.reason = "Linux launcher badge unavailable: " + err.Error(); return err }
	if s.closed {
		return fail(fmt.Errorf("sender closed"))
	}
	if s.conn == nil || !s.conn.Connected() {
		conn, err := dbus.ConnectSessionBus()
		if err != nil {
			return fail(err)
		}
		s.conn = conn
	}
	for _, service := range []string{"com.canonical.Unity", "org.kde.plasmashell"} {
		var owned bool
		err := s.conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, service).Store(&owned)
		if err != nil {
			return fail(err)
		}
		if owned {
			s.reason = ""
			return nil
		}
	}
	return fail(fmt.Errorf("no compatible Unity or Plasma launcher service is running"))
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
func (s *linuxBadgeSender) emit(o seam.AlertBadgeObservation) error {
	return s.conn.Emit("/com/canonical/unity/launcherentry/gormlin", "com.canonical.Unity.LauncherEntry.Update", "application://gormlin.desktop", map[string]dbus.Variant{
		"count": dbus.MakeVariant(o.WaitingCount), "count-visible": dbus.MakeVariant(o.WaitingCount > 0), "urgent": dbus.MakeVariant(o.CeilingStopped),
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
