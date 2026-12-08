//go:build windows && cefbootstrapdll

package main

/*
#cgo CFLAGS: -DCEF_API_VERSION=CEF_API_VERSION_LAST
*/
import "C"

import (
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
)

// This is a cgo callback on the launch thread. Go's c-shared entry initializes
// the runtime and package state but does not invoke main. Do not spawn a Go
// goroutine to replace the bootstrap's process entry.
//
//export gormlinRunWindows
func gormlinRunWindows(sandboxInfo unsafe.Pointer) C.int {
	cef.SetWindowsSandboxInfo(sandboxInfo)
	return C.int(runMain())
}
