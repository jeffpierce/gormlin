//go:build windows

package nativeui

import (
	"fmt"
	"syscall"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// comCall invokes one vtable slot of a shell-allocated COM object.
func comCall(object unsafe.Pointer, index uintptr, args ...uintptr) uintptr {
	vtable := *(*unsafe.Pointer)(object)
	address := *(*uintptr)(unsafe.Add(vtable, index*unsafe.Sizeof(uintptr(0))))
	callArgs := make([]uintptr, 1, len(args)+1)
	callArgs[0] = uintptr(object)
	callArgs = append(callArgs, args...)
	result, _, _ := syscall.SyscallN(address, callArgs...)
	return result
}

func release(object unsafe.Pointer) {
	if object != nil {
		_ = comCall(object, 2)
	}
}

func failed(hr uintptr) bool { return int32(uint32(hr)) < 0 }

// hresultRefusal keeps the platform code in the wrapped error for the host log
// and reports one closed cause to the surface.
func hresultRefusal(op string, hr uintptr) error {
	return pickError(op, seam.RefusalDependencyUnavailable,
		fmt.Errorf("HRESULT 0x%08x", uint32(hr)))
}
