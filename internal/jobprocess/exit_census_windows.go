//go:build windows

package jobprocess

import (
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// maxSeenMembers bounds the members one job remembers for its exit census.
const maxSeenMembers = 16

// seenMember is a process seen in the job while the observer polled it. Its
// handle is kept so the exit code stays readable after the process ends and
// its pid cannot be mistaken for a reused one.
type seenMember struct {
	pid, ppid uint32
	image     string
	packaged  bool
	handle    windows.Handle // 0 when the process could not be opened
}

// memberCensus is the observer's bounded record of the job's members. Members
// that start and end between two 25 ms polls are not seen; members_total in
// the receipt counts every process the job ever held.
type memberCensus struct {
	seen      []seenMember
	truncated bool
}

// note records the job's current members not yet seen. Observer goroutine only.
func (p *process) noteMembers(m *memberCensus) {
	var list processIDList
	p.mu.Lock()
	var err error = windows.ERROR_INVALID_HANDLE
	if p.job != 0 && p.assigned {
		err = windows.QueryInformationJobObject(p.job, windows.JobObjectBasicProcessIdList, uintptr(unsafe.Pointer(&list)), uint32(unsafe.Sizeof(list)), nil)
	}
	p.mu.Unlock()
	if err != nil && err != windows.ERROR_MORE_DATA {
		return
	}
	for _, id := range list.IDs[:min(list.Listed, maxListedDescendants)] {
		if m.has(uint32(id)) {
			continue
		}
		if len(m.seen) >= maxSeenMembers {
			m.truncated = true
			continue
		}
		m.seen = append(m.seen, openMember(uint32(id)))
	}
}

func (m *memberCensus) has(pid uint32) bool {
	for _, s := range m.seen {
		if s.pid == pid {
			return true
		}
	}
	return false
}

func (m *memberCensus) close() {
	for i := range m.seen {
		if m.seen[i].handle != 0 {
			windows.CloseHandle(m.seen[i].handle)
			m.seen[i].handle = 0
		}
	}
}

func openMember(pid uint32) seenMember {
	s := seenMember{pid: pid}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return s
	}
	s.handle = h
	var info windows.PROCESS_BASIC_INFORMATION
	if windows.NtQueryInformationProcess(h, windows.ProcessBasicInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil) == nil {
		s.ppid = uint32(info.InheritedFromUniqueProcessId)
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &size) == nil {
		s.image = filepath.Base(windows.UTF16ToString(buf[:size]))
	}
	s.packaged = packaged(h)
	return s
}

// describe is "pid<-ppid image packaged|unpackaged exit=N|running|unknown".
func (s seenMember) describe() string {
	identity := "unpackaged"
	if s.packaged {
		identity = "packaged"
	}
	exit := "unknown"
	var code uint32
	if s.handle != 0 && windows.GetExitCodeProcess(s.handle, &code) == nil {
		exit = fmt.Sprintf("exit=%d", code)
		if code == 259 { // STILL_ACTIVE
			exit = "running"
		}
	}
	return fmt.Sprintf("%d<-%d %s %s %s", s.pid, s.ppid, s.image, identity, exit)
}

// logNonzeroExit is the receipt for a root that exited nonzero: every member
// seen, with parent, image, package identity and exit code, and the message
// of an error-shaped exit code.
func (p *process) logNonzeroExit(m *memberCensus, code int64, counts accounting) {
	members := make([]string, 0, len(m.seen))
	for _, s := range m.seen {
		members = append(members, s.describe())
	}
	fields := []any{"module", "jobs", "pid", p.id.PID, "creation_token", p.id.CreationToken,
		"root_exit_code", code, "root_exit_hex", fmt.Sprintf("0x%08X", uint32(code)),
		"members_seen", len(m.seen), "members_total", counts.TotalProcesses, "members_active", counts.ActiveProcesses,
		"members", members, "census_truncated", m.truncated}
	if message := exitCodeMessage(uint32(code)); message != "" {
		fields = append(fields, "root_exit_message", message)
	}
	p.log.Info("job root exited nonzero; member census", fields...)
}

var ntdll = windows.NewLazySystemDLL("ntdll.dll")

// exitCodeMessage decodes an exit code shaped like a Windows error: an
// NTSTATUS error (0xC.......) or an HRESULT failure with a facility. A plain
// -1 (0xFFFFFFFF) or a small exit status is not decoded.
func exitCodeMessage(code uint32) string {
	var flags uint32 = windows.FORMAT_MESSAGE_FROM_SYSTEM | windows.FORMAT_MESSAGE_IGNORE_INSERTS
	var module uintptr
	switch {
	case code&0xF0000000 == 0xC0000000:
		if ntdll.Load() != nil {
			return ""
		}
		flags = windows.FORMAT_MESSAGE_FROM_HMODULE | windows.FORMAT_MESSAGE_IGNORE_INSERTS
		module = ntdll.Handle()
	case code&0x80000000 != 0 && code != 0xFFFFFFFF && code&0x0FFF0000 != 0:
	default:
		return ""
	}
	buf := make([]uint16, 512)
	n, err := windows.FormatMessage(flags, module, code, 0, buf, nil)
	if err != nil || n == 0 {
		return ""
	}
	return fillInserts(strings.TrimSpace(windows.UTF16ToString(buf[:n])))
}
