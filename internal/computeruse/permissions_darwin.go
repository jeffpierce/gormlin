//go:build darwin && cgo

package computeruse

/*
#include "permissions_mac.h"
*/
import "C"

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/procspawn"
)

const (
	permissionPollEvery = 2 * time.Second
	// permissionPollLimit bounds the watch of an open permissions window: 900 polls, 30 minutes.
	permissionPollLimit = 900
	permissionReadLimit = 10 * time.Second
)

// OSPermissions reports the permission bits this process holds.
func OSPermissions() int { return int(C.cu_mac_permissions()) }

// RequestOSPermissions runs once at launch. When a permission computer use needs is missing it
// opens Gormlin's permissions window and keeps the rows current until every one is granted,
// the operator closes the window, or the poll limit is reached.
func RequestOSPermissions(log *slog.Logger) {
	// PROBE ONLY (branch probe/mac-mirror, never for the line): Jeff, Mon 2026-11-30 13:53 PT,
	// 'I'm not giving permissions for an app that's not done yet'. While the mirror probe file
	// exists this build asks macOS for nothing at launch: no permissions helper (whose
	// CGRequestScreenCaptureAccess raises the Screen Recording prompt), no permissions window,
	// no reset of missing rows. The probe only needs typing in a page.
	if home, homeErr := os.UserHomeDir(); homeErr == nil {
		if _, statErr := os.Stat(home + "/.gormlin/mac-mirror-probe"); statErr == nil {
			log.Info("computer use permissions not requested: mirror probe build", "module", "computer", "receipt", true)
			return
		}
	}
	exe, err := os.Executable()
	if err != nil {
		log.Warn("computer use permissions not checked", "module", "computer", "cause", err.Error())
		return
	}
	granted, err := freshPermissions(exe)
	if err != nil {
		log.Warn("computer use permissions not checked", "module", "computer", "cause", err.Error())
		return
	}
	logPermissions(log, "launch", granted)
	if granted == permAll {
		return
	}
	resetMissingPermissions(log, granted)
	C.cu_mac_permission_window_show(C.int(granted))
	for poll := 0; poll < permissionPollLimit; poll++ {
		time.Sleep(permissionPollEvery)
		if C.cu_mac_permission_window_open() == 0 {
			log.Info("computer use permissions window closed by the operator", "module", "computer", "receipt", true)
			return
		}
		next, err := freshPermissions(exe)
		if err != nil {
			log.Warn("computer use permissions not re-read", "module", "computer", "cause", err.Error())
			continue
		}
		if next == granted {
			continue
		}
		granted = next
		logPermissions(log, "changed", granted)
		C.cu_mac_permission_window_update(C.int(granted))
		if granted == permAll {
			time.Sleep(3 * time.Second) // leave "All three are on" readable before the window goes
			C.cu_mac_permission_window_close()
			return
		}
	}
	log.Warn("computer use permissions window closed: poll limit reached", "module", "computer", "polls", permissionPollLimit)
	C.cu_mac_permission_window_close()
}

func freshPermissions(exe string) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), permissionReadLimit)
	defer cancel()
	out, err := procspawn.CommandContext(ctx, exe, PermissionsFlag).Output()
	if err != nil {
		return 0, fmt.Errorf("permissions helper: %w", err)
	}
	granted, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || granted < 0 || granted > permAll {
		return 0, fmt.Errorf("permissions helper printed %q", strings.TrimSpace(string(out)))
	}
	return granted, nil
}

func logPermissions(log *slog.Logger, when string, granted int) {
	log.Info("computer use permissions", "module", "computer", "receipt", true, "when", when,
		"screen_recording", granted&PermScreenRecording != 0, "accessibility", granted&PermAccessibility != 0,
		"input_monitoring", granted&PermInputMonitoring != 0)
}
