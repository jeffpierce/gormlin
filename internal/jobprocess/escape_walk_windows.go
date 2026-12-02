//go:build windows

package jobprocess

import (
	"fmt"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// listChildren is the process walk a scan matches the tree against; a test
// replaces it to present a stale walk.
var listChildren = processChildren

var procNtGetNextProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtGetNextProcess")

// processChildren lists the processes this user can open by parent pid. It
// walks them with NtGetNextProcess, about 1-3 ms for 400 processes, where a
// Toolhelp32 snapshot, which also copies every thread, took 12-60 ms
// (measured 2026-12-01). A process this user cannot open is not one it could
// end either. Toolhelp32 remains the fallback. Neither needs admin rights.
// The walk is stale by the time it is read: a scan checks every match again
// on the process it opens (verifiedChild).
func processChildren() (map[uint32][]procEntry, error) {
	if procNtGetNextProcess.Find() != nil {
		return snapshotChildren()
	}
	children := make(map[uint32][]procEntry, 64)
	var h windows.Handle
	for {
		var next windows.Handle
		status, _, _ := procNtGetNextProcess.Call(uintptr(h), uintptr(windows.PROCESS_QUERY_LIMITED_INFORMATION), 0, 0, uintptr(unsafe.Pointer(&next)))
		if h != 0 {
			windows.CloseHandle(h)
		}
		if status == 0x8000001A { // STATUS_NO_MORE_ENTRIES
			break
		}
		if status != 0 {
			return nil, failure("escape_process_walk", fmt.Errorf("NtGetNextProcess status 0x%08X", uint32(status)))
		}
		h = next
		pid, ppid, ok := processParent(h)
		if ok && pid != ppid {
			children[ppid] = append(children[ppid], procEntry{pid: pid})
		}
	}
	return children, nil
}

// processParent reads the pid and the creating process's pid of the process
// behind h, so the answer is about that very process, not a reuse of its pid.
func processParent(h windows.Handle) (pid, ppid uint32, ok bool) {
	var info windows.PROCESS_BASIC_INFORMATION
	if windows.NtQueryInformationProcess(h, windows.ProcessBasicInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil) != nil {
		return 0, 0, false
	}
	return uint32(info.UniqueProcessId), uint32(info.InheritedFromUniqueProcessId), true
}

// snapshotChildren lists every process by parent pid (Toolhelp32; no admin).
func snapshotChildren() (map[uint32][]procEntry, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, failure("escape_snapshot", err)
	}
	defer windows.CloseHandle(snap)
	children := make(map[uint32][]procEntry, 64)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if e.ProcessID != e.ParentProcessID {
			children[e.ParentProcessID] = append(children[e.ParentProcessID], procEntry{e.ProcessID, filepath.Base(windows.UTF16ToString(e.ExeFile[:]))})
		}
	}
	return children, nil
}
