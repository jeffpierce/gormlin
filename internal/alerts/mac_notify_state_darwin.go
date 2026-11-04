//go:build darwin && cgo

package alerts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// UNAuthorizationStatus, UNNotificationSetting and UNAlertStyle values.
const (
	macAuthNotDetermined = 0
	macAuthDenied        = 1
	macAuthAuthorized    = 2
	macAuthProvisional   = 3
	macSettingDisabled   = 1
	macAlertStyleNone    = 0
)

// center is UNNotificationSettings.notificationCenterSetting.
type macSettings struct{ authorization, alert, badge, style, center int }

// delivering: macOS accepts Gormlin's notices at all.
func (s *macSettings) delivering() bool {
	return s != nil && (s.authorization == macAuthAuthorized || s.authorization == macAuthProvisional)
}

// bannerless: macOS accepts the notice but shows no banner or alert for it.
func (s *macSettings) bannerless() bool {
	return s.delivering() && (s.alert == macSettingDisabled || s.style == macAlertStyleNone)
}

// macNotificationState is the one macOS notification-center client for the
// process. The toast and Dock-badge senders share it because the operator's
// single System Settings > Notifications > Gormlin entry governs both.
type macNotificationState struct {
	once      sync.Once
	log       atomic.Pointer[slog.Logger]
	bundled   atomic.Bool
	early     atomic.Bool                 // click delegate installed before launch finished
	settings  atomic.Pointer[macSettings] // nil until macOS answers
	authError atomic.Pointer[string]      // the permission request's error, if any
	readAt    atomic.Int64
	sequence  atomic.Int32

	mu     sync.Mutex
	posts  map[int32]chan error
	badges map[int32]chan bool
}

var macNotifications = &macNotificationState{posts: map[int32]chan error{}, badges: map[int32]chan bool{}}

func (m *macNotificationState) logger() *slog.Logger {
	if log := m.log.Load(); log != nil {
		return log
	}
	return slog.Default()
}

// start asks macOS for permission once. The first run shows the system prompt;
// the answer, and every later change, arrives through observeSettings.
func (m *macNotificationState) start(log *slog.Logger) {
	if log != nil {
		m.log.CompareAndSwap(nil, log)
	}
	m.once.Do(func() {
		m.bundled.Store(macBundled())
		if !m.bundled.Load() {
			m.logger().Info("alerts macOS notifications unavailable", "module", "alerts", "receipt", true, "effect", "OS notifications are off; in-app alerts still deliver",
				"cause", "not_app_bundle", "reason", macReasonNotBundled)
			return
		}
		m.readAt.Store(time.Now().UnixNano())
		macStart()
		m.logger().Info("alerts macOS notification permission requested", "module", "alerts", "receipt", true,
			"options", "alert,sound,badge", "delegate_installed_before_launch", m.early.Load())
		if !m.early.Load() {
			m.logger().Warn("alerts macOS notification delegate installed late", "module", "alerts", "receipt", true,
				"effect", "a notification click that launches Gormlin may not reach the activation relay",
				"cause", "InstallMacNotificationDelegate did not run before NSApp finished launching")
		}
	})
}

// InstallMacNotificationDelegate puts the notification-click delegate in place
// on the main thread before NSApp finishes launching, which macOS requires for
// a click that cold-launches Gormlin to be delivered. Its receipt is logged by
// start, once logging is configured; a click that arrives earlier is held by
// the activation relay hand-off (native_sink.go).
func InstallMacNotificationDelegate() {
	macNotifications.early.Store(macInstallDelegate())
}

// refreshIfStale re-reads the operator's settings at most every five seconds,
// so a change in System Settings reaches the Alerts surface without a restart.
func (m *macNotificationState) refreshIfStale() {
	if !m.bundled.Load() {
		return
	}
	now := time.Now().UnixNano()
	last := m.readAt.Load()
	if now-last < int64(5*time.Second) || !m.readAt.CompareAndSwap(last, now) {
		return
	}
	macRefresh()
}

func (m *macNotificationState) current() *macSettings {
	m.refreshIfStale()
	return m.settings.Load()
}

func (m *macNotificationState) authorizationError() string {
	if text := m.authError.Load(); text != nil {
		if settings := m.settings.Load(); settings == nil || settings.authorization != macAuthAuthorized {
			return *text
		}
	}
	return ""
}

func (m *macNotificationState) observeAuthorization(granted bool, code int64, text string) {
	if code != 0 {
		refusal := fmt.Sprintf("UNErrorDomain %d: %s", code, text)
		m.authError.Store(&refusal)
		m.logger().Warn("alerts macOS notification permission refused", "module", "alerts", "receipt", true,
			"effect", "OS notifications will not show until permission is granted in System Settings",
			"granted", granted, "error_code", code, "error", text)
		return
	}
	m.authError.Store(nil)
	m.logger().Info("alerts macOS notification permission answered", "module", "alerts", "receipt", true,
		"granted", granted)
}

func (m *macNotificationState) observeSettings(next macSettings) {
	previous := m.settings.Swap(&next)
	if previous != nil && *previous == next {
		return
	}
	attrs := []any{"module", "alerts", "receipt", true, "authorization", macAuthorizationName(next.authorization),
		"alerts_enabled", next.alert != macSettingDisabled, "badges_enabled", next.badge != macSettingDisabled,
		"alert_style", next.style, "notification_center_enabled", next.center != macSettingDisabled}
	if !next.delivering() || next.bannerless() || next.badge == macSettingDisabled {
		m.logger().Warn("alerts macOS notification settings degrade delivery", append(attrs,
			"effect", "OS notifications or badges are reduced by the system settings",
			"toast_reason", macToastReason(&next, true), "badge_reason", macBadgeReason(&next, true))...)
		return
	}
	m.logger().Info("alerts macOS notification settings observed", attrs...)
}

func (m *macNotificationState) post(ctx context.Context, identifier, title, body, thread, activation string) error {
	id := m.sequence.Add(1)
	reply := make(chan error, 1)
	m.mu.Lock()
	m.posts[id] = reply
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.posts, id)
		m.mu.Unlock()
	}()
	if !macPost(identifier, title, body, thread, activation, id) {
		return errors.New("alerts: macOS notification request could not be built")
	}
	select {
	case err := <-reply:
		return err
	case <-ctx.Done():
		return fmt.Errorf("alerts: macOS Notification Center did not confirm the notice: %w", ctx.Err())
	}
}

func (m *macNotificationState) observePosted(id int32, code int64, text string) {
	var err error
	if code != 0 {
		err = fmt.Errorf("alerts: macOS refused the notification (UNErrorDomain %d): %s", code, text)
	}
	m.mu.Lock()
	reply := m.posts[id]
	m.mu.Unlock()
	if reply != nil {
		reply <- err
	}
}

func (m *macNotificationState) setBadge(ctx context.Context, label string) error {
	id := m.sequence.Add(1)
	reply := make(chan bool, 1)
	m.mu.Lock()
	m.badges[id] = reply
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.badges, id)
		m.mu.Unlock()
	}()
	if !macSetBadge(label, id) {
		return errors.New("alerts: Dock badge update could not be queued (no NSApp)")
	}
	select {
	case applied := <-reply:
		if !applied {
			return errors.New("alerts: NSApp has no Dock tile")
		}
		return nil
	case <-ctx.Done():
		return fmt.Errorf("alerts: main thread did not apply the Dock badge: %w", ctx.Err())
	}
}

func (m *macNotificationState) observeBadge(id int32, applied bool) {
	m.mu.Lock()
	reply := m.badges[id]
	m.mu.Unlock()
	if reply != nil {
		reply <- applied
	}
}

func macAuthorizationName(status int) string {
	switch status {
	case macAuthNotDetermined:
		return "not_determined"
	case macAuthDenied:
		return "denied"
	case macAuthAuthorized:
		return "authorized"
	case macAuthProvisional:
		return "provisional"
	default:
		return fmt.Sprintf("status_%d", status)
	}
}
