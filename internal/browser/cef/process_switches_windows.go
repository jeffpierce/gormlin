//go:build windows

package cef

/*
#include "shim_process_switches.h"
*/
import "C"

import "strings"

// processSwitches names the Chromium switches the shim appends to every CEF
// process, read from the shim's own list (shim_process_switches.c) so the
// cef.host.start receipt cannot drift from what CEF actually received.
func processSwitches() string {
	n := int(C.shim_process_switch_count())
	names := make([]string, 0, n)
	for i := 0; i < n; i++ {
		names = append(names, C.GoString(C.shim_process_switch_name(C.int(i))))
	}
	return strings.Join(names, ",") + " ; no-call-home: " + callhomeSwitches()
}
