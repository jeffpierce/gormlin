//go:build windows

package jobprocess

import (
	"path/filepath"
	"time"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

// maxListedDescendants bounds the pid list read from the job object; the count
// of every active process is still reported.
const maxListedDescendants = 32

// JOBOBJECT_BASIC_PROCESS_ID_LIST with a fixed-size tail.
type processIDList struct {
	Assigned, Listed uint32
	IDs              [maxListedDescendants]uintptr
}

// recordRootExit keeps the root's exit as an immutable fact for RootExitNotice.
// It is called once, by the observer, when the root's exit is first seen.
func (p *process) recordRootExit(code int64) {
	p.rootExit.Store(&rootExitFact{code: code, at: time.Now().UTC()})
}

type rootExitFact struct {
	code int64
	at   time.Time
}

// RootExitNotice names the processes still in the job after the root exited.
// It never blocks: it reads the job's pid list under the same short native
// lock as the other handle calls, and reports false once the root has not yet
// exited, the group is empty, or the job handle is gone.
func (p *process) RootExitNotice() (seam.JobRootExitNotice, bool) {
	fact := p.rootExit.Load()
	if fact == nil {
		return seam.JobRootExitNotice{}, false
	}
	select {
	case <-p.done:
		return seam.JobRootExitNotice{}, false // observation ended: group empty or cleaned up
	default:
	}
	var list processIDList
	p.mu.Lock()
	var err error
	if p.job != 0 && p.assigned {
		err = windows.QueryInformationJobObject(p.job, windows.JobObjectBasicProcessIdList, uintptr(unsafe.Pointer(&list)), uint32(unsafe.Sizeof(list)), nil)
	} else {
		err = windows.ERROR_INVALID_HANDLE
	}
	p.mu.Unlock()
	// ERROR_MORE_DATA still fills the list with the first entries.
	if err != nil && err != windows.ERROR_MORE_DATA {
		p.log.Debug("job descendant listing unavailable", "module", "jobs", "pid", p.id.PID, "cause", err.Error())
		return seam.JobRootExitNotice{}, false
	}
	// Descendants that left the job are still this command's running tree.
	escaped := p.escapes.runningEscapes()
	if list.Assigned == 0 && len(escaped) == 0 {
		return seam.JobRootExitNotice{}, false
	}
	notice := seam.JobRootExitNotice{RootExitCode: fact.code, RootExitedAt: fact.at, DescendantCount: int(list.Assigned) + len(escaped)}
	for _, id := range list.IDs[:min(list.Listed, maxListedDescendants)] {
		notice.Descendants = append(notice.Descendants, seam.JobDescendant{PID: uint32(id), Image: imageName(uint32(id))})
	}
	for _, n := range escaped {
		notice.Descendants = append(notice.Descendants, seam.JobDescendant{PID: n.pid, Image: n.image + " (left the job)"})
	}
	return notice, true
}

// imageName is the executable's base name, or empty when the process cannot be
// opened (it exited since the listing, or belongs to another security context).
func imageName(pid uint32) string {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(handle)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(handle, 0, &buf[0], &size); err != nil {
		return ""
	}
	return filepath.Base(windows.UTF16ToString(buf[:size]))
}

var _ seam.JobRootExitObserver = (*process)(nil)
