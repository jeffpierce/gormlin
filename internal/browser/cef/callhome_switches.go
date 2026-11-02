//go:build windows || darwin || linux

package cef

/*
#include "shim_process_switches.h"
*/
import "C"

import (
	"strings"
	"unsafe"
)

// callhomeSwitches names the switches that stop Chromium's own network
// requests, read from the shim's list (shim_callhome_switches.c) so the
// cef.host.start receipt cannot drift from what every CEF process received.
// All three operating systems append the same list.
func callhomeSwitches() string {
	n := int(C.shim_callhome_switch_count())
	out := make([]string, 0, n)
	buf := make([]byte, 1024)
	for i := 0; i < n; i++ {
		got := int(C.shim_callhome_switch_text(C.int(i), (*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf))))
		out = append(out, string(buf[:got]))
	}
	return strings.Join(out, " ")
}
