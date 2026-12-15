//go:build ceftrustedinput && windows

package main

import (
	"context"
	"testing"
	"time"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"golang.org/x/sys/windows"
)

type axProcessSample struct{ cpu100ns, private uint64 }
type axResourceSample map[uint32]axProcessSample

type processMemoryCountersEx struct {
	cb, pageFaults                           uint32
	peakWorkingSet, workingSet               uintptr
	quotaPeakPagedPool, quotaPagedPool       uintptr
	quotaPeakNonPagedPool, quotaNonPagedPool uintptr
	pagefile, peakPagefile, privateUsage     uintptr
}

func measureAXAccessibilityForWitness(t *testing.T, host any, handle cef.Handle) {
	t.Helper()
	controller, ok := host.(interface {
		SetPlatformAccessibilityForWitness(context.Context, cef.Handle, bool) error
		RestorePlatformAccessibilityDefaultForWitness(context.Context, cef.Handle) error
	})
	if !ok {
		t.Log("AX resource sample unavailable in this baseline")
		return
	}
	measureAXAccessibilityResourceCost(t, controller, handle)
}

func sampleAXProcessTree() (axResourceSample, error) {
	root := uint32(windows.GetCurrentProcessId())
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return axResourceSample{}, err
	}
	defer windows.CloseHandle(snapshot)
	parents := map[uint32]uint32{}
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err := windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		parents[entry.ProcessID] = entry.ParentProcessID
	}
	owned := map[uint32]bool{root: true}
	for changed := true; changed; {
		changed = false
		for pid, parent := range parents {
			if !owned[pid] && owned[parent] {
				owned[pid], changed = true, true
			}
		}
	}
	psapi := windows.NewLazySystemDLL("psapi.dll")
	getMemory := psapi.NewProc("GetProcessMemoryInfo")
	sample := axResourceSample{}
	for pid := range owned {
		access := uint32(windows.PROCESS_QUERY_INFORMATION | windows.PROCESS_VM_READ)
		process, openErr := windows.OpenProcess(access, false, pid)
		if openErr != nil {
			continue
		}
		var created, exited, kernel, user windows.Filetime
		if err := windows.GetProcessTimes(process, &created, &exited, &kernel, &user); err == nil {
			entry := axProcessSample{cpu100ns: filetime100ns(kernel) + filetime100ns(user)}
			var memory processMemoryCountersEx
			memory.cb = uint32(unsafe.Sizeof(memory))
			if result, _, _ := getMemory.Call(uintptr(process), uintptr(unsafe.Pointer(&memory)), uintptr(memory.cb)); result != 0 {
				entry.private = uint64(memory.privateUsage)
			}
			sample[pid] = entry
		}
		windows.CloseHandle(process)
	}
	if len(sample) == 0 {
		return sample, windows.ERROR_INVALID_DATA
	}
	return sample, nil
}

func filetime100ns(value windows.Filetime) uint64 {
	return uint64(value.HighDateTime)<<32 | uint64(value.LowDateTime)
}

func measureAXAccessibilityResourceCost(t *testing.T, controller interface {
	SetPlatformAccessibilityForWitness(context.Context, cef.Handle, bool) error
	RestorePlatformAccessibilityDefaultForWitness(context.Context, cef.Handle) error
}, handle cef.Handle) {
	t.Helper()
	ctx := context.Background()
	if err := controller.SetPlatformAccessibilityForWitness(ctx, handle, true); err != nil {
		t.Fatalf("enable AX for resource sample: %v", err)
	}
	defer func() {
		if err := controller.RestorePlatformAccessibilityDefaultForWitness(context.Background(), handle); err != nil {
			t.Errorf("restore AX default after resource sample: %v", err)
		}
	}()
	measure := func() (axResourceSample, axResourceSample, time.Duration) {
		before, err := sampleAXProcessTree()
		if err != nil {
			t.Fatalf("sample AX process tree: %v", err)
		}
		started := time.Now()
		time.Sleep(2 * time.Second)
		after, err := sampleAXProcessTree()
		if err != nil {
			t.Fatalf("sample AX process tree: %v", err)
		}
		return before, after, time.Since(started)
	}
	enabledBefore, enabledAfter, enabledWindow := measure()
	if err := controller.SetPlatformAccessibilityForWitness(ctx, handle, false); err != nil {
		t.Fatalf("disable AX for resource sample: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	disabledBefore, disabledAfter, disabledWindow := measure()
	stable := map[uint32]bool{}
	for pid := range enabledBefore {
		_, enabledAfterOK := enabledAfter[pid]
		_, disabledBeforeOK := disabledBefore[pid]
		_, disabledAfterOK := disabledAfter[pid]
		if enabledAfterOK && disabledBeforeOK && disabledAfterOK {
			stable[pid] = true
		}
	}
	metrics := func(before, after axResourceSample) (cpuMS, private uint64) {
		for pid := range stable {
			start, startOK := before[pid]
			end, endOK := after[pid]
			if !startOK || !endOK || end.cpu100ns < start.cpu100ns {
				continue
			}
			cpuMS += (end.cpu100ns - start.cpu100ns) / 10000
			private += end.private
		}
		return cpuMS, private
	}
	enabledCPU, enabledPrivate := metrics(enabledBefore, enabledAfter)
	disabledCPU, disabledPrivate := metrics(disabledBefore, disabledAfter)
	t.Logf("AX resource sample page_static=true enabled_window_ms=%d enabled_cpu_ms=%d enabled_private_bytes=%d processes=%d disabled_window_ms=%d disabled_cpu_ms=%d disabled_private_bytes=%d processes=%d",
		enabledWindow.Milliseconds(), enabledCPU, enabledPrivate, len(enabledAfter),
		disabledWindow.Milliseconds(), disabledCPU, disabledPrivate, len(disabledAfter))
	t.Logf("AX resource stable_processes=%d (same PIDs across both 2s intervals); memory sums include only those PIDs", len(stable))
}
