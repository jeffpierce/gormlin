//go:build darwin

package main

import (
	"fmt"
	"io"
	"runtime"

	"github.com/jeffpierce/gormlin/internal/alerts"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/defaultbrowser"
)

// Bootstrap and the Views host both run on the process's original macOS thread.
func lockCEFMainThread() { runtime.LockOSThread() }

func runOnPlatform(args []string, stdout, stderr io.Writer, gate Gate, gateErr error) int {
	code := exitFailure
	// macOS hands the click that cold-launched Gormlin only to a notification
	// delegate set before NSApp finishes launching.
	cef.OnMacApplicationCreated(alerts.InstallMacNotificationDelegate)
	// A link clicked while Gormlin is the default browser is a kAEGetURL Apple
	// event, delivered to the handler registered by the time launch completes.
	cef.OnMacApplicationCreated(defaultbrowser.InstallNativeHandlers)
	err := cef.RunMainThread(func() error {
		code = run(args, stdout, stderr, gate, gateErr)
		return nil
	})
	if err != nil {
		fmt.Fprintf(stderr, "gormlin: CEF main thread: %v\n", err)
		alertEarlyFailureArgs("cef-main-thread", err, args, stderr)
		return exitFailure
	}
	return code
}
