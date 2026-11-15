//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

//export goCefPagePermissionTerminal
func goCefPagePermissionTerminal(epoch, browser, generation C.ulonglong, kind, handle C.int,
	id C.ulonglong, cause C.int) {
	owner, live := nativeHosts.Load(uint64(epoch))
	if !live {
		return
	}
	reader := owner.(*Host).pagePermissionPolicy.Load()
	if reader == nil || reader.lifecycle.Terminal == nil {
		return
	}
	state := PagePermissionCallbackGone
	if cause == 1 || cause == 6 || cause == 12 {
		state = PagePermissionCallbackConsumed
	}
	why := map[int]string{1: "answered", 2: "page_dismissed", 3: "browser_closed", 4: "page_navigated", 6: "once_capacity_refused", 7: "profile_retiring", 8: "shutdown", 12: "cancelled"}[int(cause)]
	// The native slot is already detached. No logging, event queue, native
	// call, general owner lock or wait is allowed in this reliable memory port.
	reader.lifecycle.Terminal(permissionProfile(uint64(epoch), uint64(browser), uint64(generation), int(kind), Handle(handle)),
		uint64(id), state, why)
}
