//go:build darwin

package cef

/*
#include "shim.h"
*/
import "C"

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
