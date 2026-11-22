//go:build windows

package jobprocess

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A packaged app such as the Microsoft Store pwsh runs every instance in one
// desktop-app environment per session. That environment is a job nested in
// the job of whichever instance started it, so every later packaged launch,
// from any job, is ALSO a member of that first job (gormlin_bugs:135). Its
// accounting then never reaches zero while other jobs run, and terminating or
// closing it would kill their trees. A member that also belongs to a job
// created after this one is that newer job's process, never this one's: a
// process's jobs form one nested chain, and this job's own tree only enters a
// newer job by being started inside that job's tree.
//
// An alias root is never given the job list (createContainedProcess), so a
// root never starts the environment inside its job. A descendant still can,
// for example a cmd or go root that runs pwsh; this census covers that case.

// maxCensusMembers bounds one membership read; a larger group is not judged.
const maxCensusMembers = 512

// launchesInFlight counts launches whose child exists but whose job is not
// yet registered: such a child is not yet distinguishable from an own member.
var launchesInFlight atomic.Int32

// awaitLaunches waits, bounded, until no launch is between creation and
// registration. It reports whether one was waited for.
func awaitLaunches() bool {
	waited := false
	for deadline := time.Now().Add(250 * time.Millisecond); launchesInFlight.Load() > 0 && time.Now().Before(deadline); {
		waited = true
		time.Sleep(5 * time.Millisecond)
	}
	return waited
}

var liveJobs = struct {
	sync.Mutex
	next uint64
	all  map[*process]uint64
}{all: make(map[*process]uint64)}

// registerJob gives p its creation order before its observer starts.
func registerJob(p *process) {
	liveJobs.Lock()
	liveJobs.next++
	p.seq = liveJobs.next
	liveJobs.all[p] = p.seq
	liveJobs.Unlock()
}

func unregisterJob(p *process) {
	liveJobs.Lock()
	delete(liveJobs.all, p)
	liveJobs.Unlock()
}

// newerJobs lists jobs created after seq. Callers lock each one alone, oldest
// first relative to themselves, so two censuses never wait on each other.
func newerJobs(seq uint64) []*process {
	liveJobs.Lock()
	defer liveJobs.Unlock()
	var out []*process
	for p, s := range liveJobs.all {
		if s > seq {
			out = append(out, p)
		}
	}
	return out
}

var procIsProcessInJob = windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")

func inJob(process, job windows.Handle) bool {
	var result int32
	r, _, _ := procIsProcessInJob.Call(uintptr(process), uintptr(job), uintptr(unsafe.Pointer(&result)))
	return r != 0 && result != 0
}

// census sorts the active members into this job's own and other jobs'.
type census struct {
	own      []uint32 // includes members whose owner could not be read
	foreign  int
	sample   []string // "pid:image@owner-root-pid", bounded
	complete bool
}

func (c census) describe() string { return strings.Join(c.sample, ",") }

type memberList struct {
	Assigned, Listed uint32
	IDs              [maxCensusMembers]uintptr
}

// takeCensus reads the membership; the caller holds p.mu.
func (p *process) takeCensusLocked() census {
	if p.seq == 0 || p.job == 0 || !p.assigned {
		return census{}
	}
	list := new(memberList)
	err := windows.QueryInformationJobObject(p.job, windows.JobObjectBasicProcessIdList, uintptr(unsafe.Pointer(list)), uint32(unsafe.Sizeof(*list)), nil)
	if err != nil {
		return census{}
	}
	c := census{complete: list.Assigned <= list.Listed}
	newer := newerJobs(p.seq)
	for _, id := range list.IDs[:min(list.Listed, maxCensusMembers)] {
		pid := uint32(id)
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if err == windows.ERROR_INVALID_PARAMETER {
			continue // exited since the listing
		}
		var owner *process
		if err == nil {
			owner = ownerAmong(h, newer)
			windows.CloseHandle(h)
		}
		if owner == nil {
			c.own = append(c.own, pid)
			continue
		}
		c.foreign++
		if len(c.sample) < 8 {
			c.sample = append(c.sample, fmt.Sprintf("%d:%s@%d", pid, imageName(pid), owner.id.PID))
		}
	}
	return c
}

func (p *process) takeCensus() census {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.takeCensusLocked()
}

func ownerAmong(process windows.Handle, jobs []*process) *process {
	for _, j := range jobs {
		j.mu.Lock()
		member := j.job != 0 && j.assigned && inJob(process, j.job)
		j.mu.Unlock()
		if member {
			return j
		}
	}
	return nil
}

// censusTicks is the observer's census interval in 25 ms ticks: 250 ms for
// the first 10 s, then 2 s, so a long-lived group costs little.
func censusTicks(tick int) int {
	if tick < 400 {
		return 10
	}
	return 80
}

// foreignWatch keeps the observer's one-time notices for one job.
type foreignWatch struct{ noticed, releaseFailed bool }

// ownGroupEnded reports, after the root exited with members still counted,
// whether every remaining member belongs to a newer job. Only then, and only
// after kill-on-close is cleared, is this job's own group over.
func (p *process) ownGroupEnded(w *foreignWatch, active uint32) bool {
	c := p.takeCensus()
	if c.foreign == 0 {
		return false
	}
	fields := []any{"module", "jobs", "pid", p.id.PID, "creation_token", p.id.CreationToken, "active_processes", active,
		"own_active", len(c.own), "foreign_active", c.foreign, "foreign", c.describe(), "census_complete", c.complete}
	if !w.noticed {
		w.noticed = true
		p.log.Info("job group holds other jobs' processes", append(fields,
			"cause", "a packaged app's shared desktop-app environment is nested in this job",
			"effect", "they are not counted as this job's; it settles when its own members end")...)
	}
	if !c.complete || len(c.own) > 0 {
		return false
	}
	p.mu.Lock()
	err := p.releaseForeignLocked()
	p.mu.Unlock()
	if err != nil {
		if !w.releaseFailed {
			w.releaseFailed = true
			p.log.Error("job own group ended but other jobs' processes could not be released", append(append(fields, errorFields(err)...),
				"effect", "job keeps waiting for its whole job object, as before")...)
		}
		return false
	}
	p.log.Info("job own group ended; other jobs' processes left running", append(fields, "kill_on_close_cleared", true)...)
	return true
}

// releaseForeignLocked clears kill-on-close once this job's own members are
// gone, so closing its handle cannot end the other jobs' processes still
// counted in it. Each of those stays bound to its own job's kill-on-close.
func (p *process) releaseForeignLocked() error {
	if p.job == 0 {
		return failure("foreign_release_closed", windows.ERROR_INVALID_HANDLE)
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	_, err := windows.SetInformationJobObject(p.job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	if err != nil {
		return failure("foreign_release", err)
	}
	return nil
}

// terminateGroupLocked ends this job's group. With no other job's process in
// it, that is the whole job object, as always. Otherwise only its own members
// are terminated, re-read a few times for children started meanwhile, and the
// other jobs' processes are spared. The caller holds p.mu.
func (p *process) terminateGroupLocked() (error, func()) {
	awaitLaunches()
	c := p.takeCensusLocked()
	if c.foreign == 0 || !c.complete {
		return windows.TerminateJobObject(p.job, 1), nil
	}
	spared, sample, killed, failed := c.foreign, c.describe(), 0, 0
	for pass := 0; pass < 4 && len(c.own) > 0; pass++ {
		if awaitLaunches() {
			if c = p.takeCensusLocked(); len(c.own) == 0 {
				break
			}
		}
		ended, unended := p.terminateMembersLocked(c.own)
		killed, failed = killed+ended, failed+unended
		c = p.takeCensusLocked()
	}
	remaining := len(c.own)
	notice := func() {
		p.log.Warn("job group termination spared other jobs' processes", "module", "jobs", "pid", p.id.PID,
			"creation_token", p.id.CreationToken, "own_terminated", killed, "own_terminate_failed", failed,
			"own_remaining", remaining, "foreign_spared", spared, "foreign", sample,
			"cause", "a packaged app's shared desktop-app environment is nested in this job",
			"effect", "only this job's own processes were terminated")
	}
	if remaining > 0 {
		return failure("terminate_own_members", fmt.Errorf("%d own members remain after termination", remaining)), notice
	}
	return nil, notice
}

// terminateMembersLocked terminates each pid still in this job, then waits,
// bounded, for them to end: termination is asynchronous, and a process
// already exiting refuses a second TerminateProcess with access denied.
func (p *process) terminateMembersLocked(pids []uint32) (ended, unended int) {
	var handles []windows.Handle
	for _, pid := range pids {
		h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
		if err == windows.ERROR_INVALID_PARAMETER {
			ended++ // already gone
			continue
		}
		if err != nil {
			unended++
			continue
		}
		if !inJob(h, p.job) {
			windows.CloseHandle(h) // the pid left the job; it is not ours to end
			continue
		}
		_ = windows.TerminateProcess(h, 1)
		handles = append(handles, h)
	}
	deadline := time.Now().Add(500 * time.Millisecond)
	for _, h := range handles {
		wait := max(time.Until(deadline), 0)
		if r, err := windows.WaitForSingleObject(h, uint32(wait.Milliseconds())); err == nil && r == windows.WAIT_OBJECT_0 {
			ended++
		} else {
			unended++
		}
		windows.CloseHandle(h)
	}
	return ended, unended
}
