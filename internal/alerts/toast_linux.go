//go:build linux

package alerts

import (
	"context"
	"fmt"
	"html"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const notificationService = "org.freedesktop.Notifications"
const notificationPath dbus.ObjectPath = "/org/freedesktop/Notifications"

// A private bus connection owns its action subscription and all notification IDs.
// No shell command, secondary process, or global last-profile registration is used.
type linuxToastSender struct {
	mu      sync.Mutex
	conn    *dbus.Conn
	signals chan *dbus.Signal
	ids     map[uint32]string
	tags    map[string]uint32
	log     *slog.Logger
	reason  string
	cause   string
	owner   string
	closed  bool
}

func NewNativeToastSender(log *slog.Logger) ToastSender {
	if log == nil {
		log = slog.Default()
	}
	return &linuxToastSender{log: log, ids: map[uint32]string{}, tags: map[string]uint32{}}
}
func (s *linuxToastSender) Supported() bool            { return true }
func (s *linuxToastSender) ActivationReceiver() string { return "linux-notification-action" }
func (s *linuxToastSender) Reason() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reason != "" {
		return s.reason
	}
	return "New events you switch on here are sent as desktop notifications."
}
func (s *linuxToastSender) Available() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return s.prepare(ctx) == nil
}

// prepare runs under mu. Availability is observed, not inferred from GOOS.
func (s *linuxToastSender) prepare(ctx context.Context) error {
	if s.closed {
		return fmt.Errorf("alerts: Linux notification sender closed")
	}
	// The operator reads a plain sentence; the bus error goes to the log.
	fail := func(reason string, err error) error { s.noteUnavailable(reason, err); return err }
	if s.conn == nil || !s.conn.Connected() {
		conn, err := dbus.ConnectSessionBus()
		if err != nil {
			return fail(reasonNoSessionBus, err)
		}
		signals := make(chan *dbus.Signal, 64)
		conn.Signal(signals)
		err = conn.AddMatchSignalContext(ctx, dbus.WithMatchSender(notificationService), dbus.WithMatchInterface(notificationService), dbus.WithMatchObjectPath(notificationPath))
		if err != nil {
			conn.RemoveSignal(signals)
			conn.Close()
			return fail(reasonNoNotificationAnswer, err)
		}
		s.conn, s.signals = conn, signals
		s.ids, s.tags = map[uint32]string{}, map[string]uint32{}
		go s.listen(conn, signals)
	}
	var owner string
	if err := s.conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, notificationService).Store(&owner); err != nil {
		return fail(reasonNoNotificationService, err)
	}
	if owner != s.owner {
		s.ids, s.tags = map[uint32]string{}, map[string]uint32{}
		s.owner = owner
	}
	var caps []string
	if err := s.conn.Object(notificationService, notificationPath).CallWithContext(ctx, notificationService+".GetCapabilities", 0).Store(&caps); err != nil {
		return fail(reasonNoNotificationAnswer, err)
	}
	actions := false
	for _, cap := range caps {
		if cap == "actions" {
			actions = true
		}
	}
	if !actions {
		return fail(reasonNoNotificationActions, fmt.Errorf("desktop does not support notification actions"))
	}
	if s.reason != "" {
		s.log.Info("alerts Linux notification service available", "module", "alerts", "receipt", true, "owner", owner)
	}
	s.reason, s.cause = "", ""
	return nil
}

// Why desktop notifications cannot be sent, in the operator's words.
const (
	reasonNoSessionBus          = "Desktop notifications are not available in this session."
	reasonNoNotificationService = "No desktop notification service is running."
	reasonNoNotificationAnswer  = "The desktop notification service did not answer."
	reasonNoNotificationActions = "This desktop's notifications cannot open Gormlin when clicked, so none are sent."
)

// noteUnavailable runs under mu. It keeps the operator's reason and logs the
// bus error once per change, at INFO: a desktop without the service is normal.
func (s *linuxToastSender) noteUnavailable(reason string, err error) {
	cause := err.Error()
	if reason != s.reason || cause != s.cause {
		s.log.Info("alerts Linux notification service unavailable", "module", "alerts", "receipt", true,
			"reason", reason, "cause", cause, "effect", "OS toasts are not sent; in-app alerts still show")
	}
	s.reason, s.cause = reason, cause
}
func (s *linuxToastSender) Send(ctx context.Context, n ToastNotice) error {
	if strings.TrimSpace(n.Title) == "" || strings.TrimSpace(n.Body) == "" || n.Event.ID == "" {
		return fmt.Errorf("alerts: notification title, body and event identity required")
	}
	uri := n.LaunchArgument()
	if _, err := ParseActivation(uri); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.prepare(ctx); err != nil {
		return err
	}
	tag := n.Tag()
	hints := map[string]dbus.Variant{"desktop-entry": dbus.MakeVariant("gormlin"), "urgency": dbus.MakeVariant(byte(1))}
	var id uint32
	err := s.conn.Object(notificationService, notificationPath).CallWithContext(ctx, notificationService+".Notify", 0,
		"Gormlin", s.tags[tag], "gormlin", n.Title, html.EscapeString(n.Body), []string{"default", ToastActionContent}, hints, int32(-1)).Store(&id)
	if err != nil {
		return fmt.Errorf("alerts: Linux Notify: %w", err)
	}
	// mu also gates the listener: a rapid action cannot arrive before its ID is saved.
	s.ids[id], s.tags[tag] = uri, id
	return nil
}
func (s *linuxToastSender) listen(conn *dbus.Conn, signals <-chan *dbus.Signal) {
	for signal := range signals {
		if signal == nil || len(signal.Body) < 2 {
			continue
		}
		id, ok := signal.Body[0].(uint32)
		if !ok {
			continue
		}
		s.mu.Lock()
		if s.conn != conn || s.closed {
			s.mu.Unlock()
			return
		}
		uri := s.ids[id]
		if signal.Sender != s.owner {
			s.mu.Unlock()
			continue
		}
		switch signal.Name {
		case notificationService + ".NotificationClosed":
			delete(s.ids, id)
			for tag, value := range s.tags {
				if value == id {
					delete(s.tags, tag)
				}
			}
			uri = ""
		case notificationService + ".ActionInvoked":
			action, _ := signal.Body[1].(string)
			if action != "default" {
				uri = ""
			}
		default:
			uri = ""
		}
		s.mu.Unlock()
		if uri != "" {
			deliverNativeActivation(uri, s.log)
		}
	}
}
func (s *linuxToastSender) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	if s.conn != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		for id := range s.ids {
			if err := s.conn.Object(notificationService, notificationPath).CallWithContext(ctx, notificationService+".CloseNotification", 0, id).Err; err != nil {
				s.log.Warn("alerts Linux notification close failed", "module", "alerts", "notification_id", id, "cause", err, "effect", "desktop_may_retain_an_inactive_notification")
			}
		}
		s.conn.Close()
	}
	s.ids, s.tags = nil, nil
}
