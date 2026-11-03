//go:build darwin

package cef

/*
#include "shim.h"
*/
import "C"

import "log/slog"

var applicationQuitRequested = make(chan struct{}, 1)

// ApplicationQuitRequested receives from the native AppKit event boundary
// when Cmd-Q, Dock Quit, a titlebar close, or OS termination asks the process
// to exit. The caller still owns the ordinary ordered shutdown path.
func ApplicationQuitRequested() <-chan struct{} { return applicationQuitRequested }

//export goCefApplicationQuitRequested
func goCefApplicationQuitRequested() {
	select {
	case applicationQuitRequested <- struct{}{}:
	default:
	}
}

// goCefApplicationQuitCancelled is called from -[GormlinApplication
// cancelTerminate:] when a page prompt (beforeunload) cancels a quit.
//
//export goCefApplicationQuitCancelled
func goCefApplicationQuitCancelled(pending C.int) {
	log := slog.Default()
	if h := getActiveHost(); h != nil && h.log != nil {
		log = h.log
	}
	// Drop a quit request that has not yet been consumed so a cancelled quit
	// cannot shut the app down later.
	drained := false
	select {
	case <-applicationQuitRequested:
		drained = true
	default:
	}
	log.Info("browser.app.quit_cancelled", "module", moduleBrowser, "receipt", true,
		"pending_quit", pending != 0, "queued_request_dropped", drained,
		"effect", "page prompt cancelled the quit; app remains usable")
}
