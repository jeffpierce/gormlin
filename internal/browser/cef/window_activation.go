//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"fmt"
	"sync"

	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// windowActivations holds each host's activation subscribers (*Host ->
// *statewatch.Hub).
var windowActivations sync.Map

// ObserveWindowActivation returns a channel that receives after the shell's
// top-level window becomes the active window (CefWindowDelegate's
// on_window_activation_changed with active set). Activations before the
// receiver reads are one receive. Stop ends the subscription. The engine's
// thread only marks the subscription pending, so a slow receiver never holds
// it.
func (h *Host) ObserveWindowActivation() (activated <-chan struct{}, stop func(), err error) {
	if h == nil {
		return nil, nil, fmt.Errorf("cef: window activation observer requires a host")
	}
	hub, _ := windowActivations.LoadOrStore(h, &statewatch.Hub{})
	signal := hub.(*statewatch.Hub).Subscribe()
	return signal.C(), signal.Close, nil
}

//export goCefWindowActivationChanged
func goCefWindowActivationChanged(active C.int) {
	if active == 0 {
		return
	}
	h := getActiveHost()
	if h == nil {
		return
	}
	if hub, ok := windowActivations.Load(h); ok {
		hub.(*statewatch.Hub).WakeAll()
	}
}
