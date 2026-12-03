//go:build palacescale

package palace_test

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// scaleIO is the process's cumulative I/O byte counters
// (GetProcessIoCounters). They count every read and write call the process
// made (file, and the loopback embedder's socket traffic, a few KB per
// embedding), served from the OS cache or not.
type scaleIO struct{ read, written uint64 }

var (
	scaleKernel32             = windows.NewLazySystemDLL("kernel32.dll")
	scaleGetProcessIoCounters = scaleKernel32.NewProc("GetProcessIoCounters")
	scaleGetProcessMemoryInfo = scaleKernel32.NewProc("K32GetProcessMemoryInfo")
)

// scalePeakWorkingSet is the process's peak working set so far, in bytes.
func scalePeakWorkingSet() uint64 {
	var counters struct {
		CB, PageFaultCount                                 uint32
		PeakWorkingSetSize, WorkingSetSize                 uintptr
		QuotaPeakPagedPoolUsage, QuotaPagedPoolUsage       uintptr
		QuotaPeakNonPagedPoolUsage, QuotaNonPagedPoolUsage uintptr
		PagefileUsage, PeakPagefileUsage                   uintptr
	}
	counters.CB = uint32(unsafe.Sizeof(counters))
	if ok, _, _ := scaleGetProcessMemoryInfo.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&counters)), uintptr(counters.CB)); ok == 0 {
		return 0
	}
	return uint64(counters.PeakWorkingSetSize)
}

func scaleProcessIO() (scaleIO, bool) {
	var counters struct {
		ReadOperationCount, WriteOperationCount, OtherOperationCount uint64
		ReadTransferCount, WriteTransferCount, OtherTransferCount    uint64
	}
	ok, _, _ := scaleGetProcessIoCounters.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&counters)))
	if ok == 0 {
		return scaleIO{}, false
	}
	return scaleIO{read: counters.ReadTransferCount, written: counters.WriteTransferCount}, true
}

// scaleLowerPriority runs the harness below normal priority, so a game or the
// operator's own work keeps the CPU first. It reports what it did.
func scaleLowerPriority() string {
	if err := windows.SetPriorityClass(windows.CurrentProcess(), windows.BELOW_NORMAL_PRIORITY_CLASS); err != nil {
		return "unchanged: " + err.Error()
	}
	return "below_normal"
}
