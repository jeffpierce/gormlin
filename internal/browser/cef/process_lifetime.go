//go:build windows || darwin || linux

package cef

/*
#include <stdint.h>
*/
import "C"
import (
	"errors"
	"sync/atomic"
)

// CEF permits one Initialize/Shutdown lifetime per process. Pre-initialize
// setup failure may release the claim; an attempted Initialize never does.
var processNativeOwner atomic.Pointer[Host]

func (h *Host) claimProcessLifetime() error {
	if processNativeOwner.CompareAndSwap(nil, h) {
		return nil
	}
	owner := processNativeOwner.Load()
	if owner != nil && owner.life.initializeCalled.Load() {
		return errors.New("cef: native initialization already attempted in this process; restart the application")
	}
	return errors.New("cef: another host still owns native startup")
}

//export goCefInitializeEntering
func goCefInitializeEntering(epoch C.ulonglong) {
	if v, ok := nativeHosts.Load(uint64(epoch)); ok {
		v.(*Host).life.initializeCalled.Store(true)
	}
}
