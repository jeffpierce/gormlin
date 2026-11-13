//go:build linux

package oslocation

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/godbus/dbus/v5"
)

// Checks is true where Check asks the operating system.
const Checks = true

// Linux answers through the desktop location portal, the service Chromium
// reads page positions from (org.freedesktop.portal.Location on the session
// bus; the portal asks GeoClue on the system bus). Creating a session and
// closing it at once asks the portal what Chromium's first request asks,
// without starting location updates: the portal refuses with NotAllowed when
// location services are switched off in the desktop's settings.
const (
	portalName        = "org.freedesktop.portal.Desktop"
	portalPath        = "/org/freedesktop/portal/desktop"
	locationIface     = "org.freedesktop.portal.Location"
	sessionIface      = "org.freedesktop.portal.Session"
	geoclueName       = "org.freedesktop.GeoClue2"
	errNotAllowed     = "org.freedesktop.portal.Error.NotAllowed"
	errServiceUnknown = "org.freedesktop.DBus.Error.ServiceUnknown"
	errUnknownMethod  = "org.freedesktop.DBus.Error.UnknownMethod"
	errUnknownIface   = "org.freedesktop.DBus.Error.UnknownInterface"
	checkTimeout      = 5 * time.Second
)

// Check asks the portal, then whether GeoClue can answer it.
func Check() Access {
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	if got := checkPortal(ctx); got.State != Available {
		return got
	}
	return checkGeoClue(ctx)
}

func checkPortal(ctx context.Context) Access {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return Access{State: Unknown, Cause: "session_bus_unavailable"}
	}
	defer conn.Close()
	portal := conn.Object(portalName, portalPath)
	opts := map[string]dbus.Variant{"session_handle_token": dbus.MakeVariant("gormlin_location_check")}
	var session dbus.ObjectPath
	err = portal.CallWithContext(ctx, locationIface+".CreateSession", 0, opts).Store(&session)
	switch name := dbusErrorName(err); {
	case err == nil:
	case name == errNotAllowed:
		return Access{State: Off, Cause: "portal_location_services_disabled"}
	case name == errServiceUnknown:
		return Access{State: NoService, Cause: "portal_not_running"}
	case name == errUnknownMethod || name == errUnknownIface:
		return Access{State: NoService, Cause: "portal_has_no_location"}
	case errors.Is(err, context.DeadlineExceeded):
		return Access{State: Unknown, Cause: "portal_timeout"}
	case name != "":
		return Access{State: Unknown, Cause: "portal_error:" + name}
	default:
		return Access{State: Unknown, Cause: "portal_call_failed"}
	}
	if session.IsValid() {
		_ = conn.Object(portalName, session).CallWithContext(ctx, sessionIface+".Close", 0).Err
	}
	return Access{State: Available, Cause: "portal_session_created"}
}

// checkGeoClue: the portal answers every Start with a failure when GeoClue is
// neither running nor installed for the system bus to start.
func checkGeoClue(ctx context.Context) Access {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return Access{State: Unknown, Cause: "system_bus_unavailable"}
	}
	defer conn.Close()
	bus := conn.BusObject()
	var owned bool
	if err := bus.CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, geoclueName).Store(&owned); err != nil {
		return Access{State: Unknown, Cause: "geoclue_owner_query_failed"}
	}
	if owned {
		return Access{State: Available, Cause: "geoclue_running"}
	}
	var names []string
	if err := bus.CallWithContext(ctx, "org.freedesktop.DBus.ListActivatableNames", 0).Store(&names); err != nil {
		return Access{State: Unknown, Cause: "geoclue_activation_query_failed"}
	}
	if slices.Contains(names, geoclueName) {
		return Access{State: Available, Cause: "geoclue_activatable"}
	}
	return Access{State: NoService, Cause: "geoclue_not_installed"}
}

func dbusErrorName(err error) string {
	var value dbus.Error
	if errors.As(err, &value) {
		return value.Name
	}
	var ptr *dbus.Error
	if errors.As(err, &ptr) && ptr != nil {
		return ptr.Name
	}
	return ""
}
