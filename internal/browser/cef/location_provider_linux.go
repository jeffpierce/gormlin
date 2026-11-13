//go:build linux

package cef

/*
#include "shim_process_switches.h"
*/
import "C"

// linuxLocationFeatures names the Chromium features every Linux CEF process
// receives so page locations come from the desktop location portal. It is
// read from the shim's own string (shim_process_switches_linux.c), so the
// cef.host.start receipt cannot drift from what Chromium was given.
func linuxLocationFeatures() string { return C.GoString(C.shim_linux_location_features()) }
