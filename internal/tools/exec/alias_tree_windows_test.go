//go:build windows

package exec

import (
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// treeProc is one process seen under a job root: its image name, pid, parent
// pid and creation time, which together tell it from a later reuse of the pid.
type treeProc struct {
	name      string
	pid, ppid uint32
	created   time.Time
	image     string
	packaged  bool
}

// imagePath is the full path of pid's image, which tells the real package
// executable from a launch through the alias stub.
func imagePath(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

var procGetPackageFullName = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetPackageFullName")

// packagedPID reports whether pid runs with a package identity.
func packagedPID(pid uint32) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var length uint32
	r, _, _ := procGetPackageFullName.Call(uintptr(h), uintptr(unsafe.Pointer(&length)), 0)
	return windows.Errno(r) == windows.ERROR_INSUFFICIENT_BUFFER
}

func processCreated(pid uint32) (time.Time, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return time.Time{}, false
	}
	defer windows.CloseHandle(h)
	var c, e, k, u windows.Filetime
	if windows.GetProcessTimes(h, &c, &e, &k, &u) != nil {
		return time.Time{}, false
	}
	return time.Unix(0, c.Nanoseconds()), true
}

// descendants lists the live processes below root by parent pid, keeping only
// children created after their parent so a reused parent pid is not followed.
func descendants(root uint32) []treeProc {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	children := map[uint32][]treeProc{}
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snap, &entry); err == nil; err = windows.Process32Next(snap, &entry) {
		created, ok := processCreated(entry.ProcessID)
		if !ok {
			continue
		}
		p := treeProc{name: windows.UTF16ToString(entry.ExeFile[:]), pid: entry.ProcessID, ppid: entry.ParentProcessID, created: created}
		children[p.ppid] = append(children[p.ppid], p)
	}
	rootCreated, ok := processCreated(root)
	if !ok {
		return nil
	}
	var out []treeProc
	var walk func(pid uint32, after time.Time)
	walk = func(pid uint32, after time.Time) {
		for _, c := range children[pid] {
			if c.created.Before(after) || c.pid == pid {
				continue
			}
			c.image, c.packaged = imagePath(c.pid), packagedPID(c.pid)
			out = append(out, c)
			walk(c.pid, c.created)
		}
	}
	walk(root, rootCreated)
	return out
}

// alive reports whether p's exact incarnation is still running.
func alive(p treeProc) bool {
	created, ok := processCreated(p.pid)
	if !ok || !created.Equal(p.created) {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, p.pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	return windows.GetExitCodeProcess(h, &code) == nil && code == 259 // STILL_ACTIVE
}

// kill ends p's exact incarnation if it is still running; the test cleans up
// every process it started, escaped or not.
func kill(p treeProc) {
	if !alive(p) {
		return
	}
	if h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, p.pid); err == nil {
		windows.TerminateProcess(h, 1)
		windows.CloseHandle(h)
	}
}

func hasImage(procs []treeProc, name string) bool {
	for _, p := range procs {
		if strings.EqualFold(p.name, name) {
			return true
		}
	}
	return false
}

// pathHit is the first PATH directory holding name.exe, as CreateProcess and
// cmd would find it, and whether that file is an App Execution Alias.
func pathHit(path, name string) (string, bool) {
	for _, dir := range filepath.SplitList(path) {
		candidate := filepath.Join(strings.Trim(dir, `"`), name+".exe")
		attrs, err := windows.GetFileAttributes(windows.StringToUTF16Ptr(candidate))
		if err != nil || attrs&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
			continue
		}
		var data windows.Win32finddata
		h, err := windows.FindFirstFile(windows.StringToUTF16Ptr(candidate), &data)
		if err != nil {
			return candidate, false
		}
		windows.FindClose(h)
		return candidate, data.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && data.Reserved0 == 0x8000001B
	}
	return "", false
}
