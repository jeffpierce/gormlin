//go:build windows

package ollama

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

type memoryStatusEx struct {
	length                uint32
	memoryLoad            uint32
	totalPhysical         uint64
	availablePhysical     uint64
	totalPageFile         uint64
	availablePageFile     uint64
	totalVirtual          uint64
	availableVirtual      uint64
	availableExtendedVirt uint64
}

func physicalMemoryBytes() (uint64, error) {
	status := memoryStatusEx{length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")
	result, _, callErr := proc.Call(uintptr(unsafe.Pointer(&status)))
	runtime.KeepAlive(&status)
	if result == 0 {
		return 0, fmt.Errorf("GlobalMemoryStatusEx: %w", callErr)
	}
	if status.totalPhysical == 0 {
		return 0, fmt.Errorf("GlobalMemoryStatusEx: empty_total_physical")
	}
	return status.totalPhysical, nil
}
