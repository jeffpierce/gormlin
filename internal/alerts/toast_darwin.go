//go:build darwin && cgo

package alerts

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

const macReasonNotBundled = "Gormlin is not running from Gormlin.app, so macOS will not deliver its notifications or Dock badge."

// macToastSender posts hold and ceiling notices through UNUserNotificationCenter.
// A click returns the notice's gormlin://alert/open identity to the activation
// relay (native_sink.go), the same route a Windows toast click takes.
type macToastSender struct{}

func NewNativeToastSender(log *slog.Logger) ToastSender {
	macNotifications.start(log)
	return macToastSender{}
}

func (macToastSender) Supported() bool { return macNotifications.bundled.Load() }

func (macToastSender) Available() bool {
	if !macNotifications.bundled.Load() {
		return false
	}
	// Not yet read is optimistic (the answer lands within moments of start);
	// a pending prompt or a refusal is not: a notice sent into either fails.
	settings := macNotifications.current()
	return settings == nil || settings.delivering()
}

// Degraded: macOS accepts the notices but shows no banner for them (alert
// style None, or alerts off for Gormlin); the Alerts surface says so.
func (macToastSender) Degraded() bool {
	return macNotifications.bundled.Load() && macNotifications.current().bannerless()
}

func (macToastSender) ActivationReceiver() string { return macNotificationDelegateReceiver }

func (macToastSender) Reason() string {
	reason := macToastReason(macNotifications.current(), macNotifications.bundled.Load())
	if refusal := macNotifications.authorizationError(); refusal != "" {
		reason += " macOS answered the permission request with: " + refusal
	}
	return reason
}

func (macToastSender) Send(ctx context.Context, notice ToastNotice) error {
	if strings.TrimSpace(notice.Title) == "" || strings.TrimSpace(notice.Body) == "" {
		return fmt.Errorf("alerts: toast title and message are required")
	}
	if strings.TrimSpace(notice.Event.ID) == "" {
		return fmt.Errorf("alerts: toast event identity is required")
	}
	if !macNotifications.bundled.Load() {
		return fmt.Errorf("alerts: %s", macReasonNotBundled)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return macNotifications.post(ctx, ToastTag(notice.Event.ID), notice.Title, notice.Body,
		ToastGroup, ToastLaunchArgument(notice.Event))
}

func macToastReason(settings *macSettings, bundled bool) string {
	switch {
	case !bundled:
		return macReasonNotBundled
	case settings == nil:
		return "Waiting for macOS to report Gormlin's notification permission."
	case settings.authorization == macAuthDenied:
		return "Notifications for Gormlin are turned off in System Settings > Notifications > Gormlin."
	case settings.authorization == macAuthNotDetermined:
		return "macOS is waiting for an answer to Gormlin's notification permission prompt."
	case settings.authorization != macAuthAuthorized && settings.authorization != macAuthProvisional:
		return "macOS reports a notification permission state Gormlin does not deliver under (" +
			macAuthorizationName(settings.authorization) + ")."
	case settings.bannerless() && settings.center == macSettingDisabled:
		return "macOS accepts Gormlin's hold and ceiling notices but shows them neither as banners nor in Notification Center (alert style None and Show in Notification Center off in System Settings > Notifications > Gormlin)."
	case settings.bannerless():
		return "macOS keeps Gormlin's hold and ceiling notices in Notification Center without a banner (alert style None in System Settings > Notifications > Gormlin)."
	default:
		return "macOS notifications are active for new hold and ceiling events."
	}
}
