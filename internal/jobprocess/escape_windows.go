//go:build windows

package jobprocess

import (
	"fmt"
	"path/filepath"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A descendant can leave the job. A Microsoft Store app (Store pwsh, python)
// that a non-packaged member starts, through its App Execution Alias or by its
// real WindowsApps path, is created in its package's desktop-app environment,
// outside every job, and its own children follow it (gormlin_bugs:537). The job object never lists them, so
// terminate and kill-on-close miss them and its accounting reads empty while
// they run and hold the output pipes. escapeTracker finds them by parent link
// in a process snapshot: a process whose parent is a tracked member of this
// tree, created after that parent, and not in the job. Each tracked member's
// handle is held, so its pid cannot be reused while children are matched to it.

// maxTreeTracked bounds the live processes one tracker holds a handle to.
const maxTreeTracked = 256

// maxEscapesListed bounds the escapees named in the job's result.
const maxEscapesListed = 16

type treeNode struct {
	pid, ppid uint32
	created   int64 // creation FILETIME, 100 ns units
	image     string
	handle    windows.Handle
	escaped   bool
	depth     int  // root is 0; kills go deepest first
	listed    bool // the handle is owned by escapes, not nodes
	pinned    bool // a termination in progress still waits on the handle
}

func (n *treeNode) name() string { return fmt.Sprintf("%d:%s", n.pid, n.image) }

// describe is "pid:image<-ppid packaged|unpackaged" for the detection receipt.
func (n *treeNode) describe() string {
	identity := "unpackaged"
	if packaged(n.handle) {
		identity = "packaged"
	}
	return fmt.Sprintf("%s<-%d %s", n.name(), n.ppid, identity)
}

func (n *treeNode) running() bool {
	r, err := windows.WaitForSingleObject(n.handle, 0)
	return err == nil && r == uint32(windows.WAIT_TIMEOUT)
}

type escapeTracker struct {
	mu        sync.Mutex
	nodes     map[uint32]*treeNode // tree members whose children may still be matched
	escapes   []*treeNode          // escapees in discovery order, bounded; handles kept
	seen      int                  // every escapee found, listed or not
	killed    []string
	survived  []string
	truncated bool
	scans     int
	scanTime  time.Duration
}

// newEscapeTracker roots the tree at the job root. The caller still holds the
// root's own handle, so pid names exactly that process here.
func newEscapeTracker(pid uint32) *escapeTracker {
	t := &escapeTracker{nodes: map[uint32]*treeNode{}}
	if n := openNode(pid, 0, "", 0); n != nil {
		t.nodes[pid] = n
	}
	return t
}

func openNode(pid, ppid uint32, image string, depth int) *treeNode {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		if h, err = windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid); err != nil {
			return nil
		}
	}
	var c, e, k, u windows.Filetime
	if windows.GetProcessTimes(h, &c, &e, &k, &u) != nil {
		windows.CloseHandle(h)
		return nil
	}
	if image == "" {
		image = imageName(pid)
	}
	return &treeNode{pid: pid, ppid: ppid, created: int64(c.HighDateTime)<<32 | int64(c.LowDateTime), image: image, handle: h, depth: depth}
}

type procEntry struct {
	pid   uint32
	image string
}

// scan matches the current process snapshot to the tree and returns the
// escapees it found for the first time. job is this process's job handle,
// valid for the call. Members that had already ended before the snapshot can
// start nothing later; they are dropped once their children were matched.
// A nil tracker (a process built without a launch) has nothing to scan.
func (t *escapeTracker) scan(job windows.Handle) ([]*treeNode, error) {
	if t == nil {
		return nil, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.scanLocked(job)
}

func (t *escapeTracker) scanLocked(job windows.Handle) ([]*treeNode, error) {
	start := time.Now()
	defer func() { t.scans++; t.scanTime += time.Since(start) }()
	var ended []*treeNode
	for _, n := range t.nodes {
		if !n.running() {
			ended = append(ended, n)
		}
	}
	children, err := processChildren()
	if err != nil {
		return nil, err
	}
	var found []*treeNode
	queue := make([]*treeNode, 0, len(t.nodes))
	for _, n := range t.nodes {
		queue = append(queue, n)
	}
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		for _, c := range children[parent.pid] {
			if _, known := t.nodes[c.pid]; known {
				continue
			}
			if len(t.nodes) >= maxTreeTracked {
				t.truncated = true
				break
			}
			n := openNode(c.pid, parent.pid, c.image, parent.depth+1)
			if n == nil {
				continue // ended since the snapshot, or not ours to open
			}
			if n.created < parent.created {
				windows.CloseHandle(n.handle) // older than the parent: a reused parent pid
				continue
			}
			n.escaped = !inJob(n.handle, job)
			t.nodes[n.pid] = n
			queue = append(queue, n)
			if n.escaped {
				t.seen++
				found = append(found, n)
				if len(t.escapes) < maxEscapesListed {
					n.listed = true
					t.escapes = append(t.escapes, n)
				}
			}
		}
	}
	for _, n := range ended {
		delete(t.nodes, n.pid)
		if !n.listed && !n.pinned {
			windows.CloseHandle(n.handle)
		}
	}
	return found, nil
}

var procNtGetNextProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtGetNextProcess")

// processChildren lists the processes this user can open by parent pid. It
// walks them with NtGetNextProcess, about 1-3 ms for 400 processes, where a
// Toolhelp32 snapshot, which also copies every thread, took 12-60 ms
// (measured 2026-12-01). A process this user cannot open is not one it could
// end either. Toolhelp32 remains the fallback. Neither needs admin rights.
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
		var info windows.PROCESS_BASIC_INFORMATION
		if windows.NtQueryInformationProcess(h, windows.ProcessBasicInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil) != nil {
			continue
		}
		pid, ppid := uint32(info.UniqueProcessId), uint32(info.InheritedFromUniqueProcessId)
		if pid != ppid {
			children[ppid] = append(children[ppid], procEntry{pid: pid})
		}
	}
	return children, nil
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

// runningEscapes names the escapees still running, deepest first.
func (t *escapeTracker) runningEscapes() []*treeNode {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.runningLocked()
}

func (t *escapeTracker) runningLocked() []*treeNode {
	var out []*treeNode
	for _, n := range t.nodes {
		if n.escaped && n.running() {
			out = append(out, n)
		}
	}
	sortDeepestFirst(out)
	return out
}

func sortDeepestFirst(list []*treeNode) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j].depth > list[j-1].depth; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

func names(list []*treeNode) []string {
	out := make([]string, 0, len(list))
	for _, n := range list {
		out = append(out, n.name())
	}
	return out
}

func (t *escapeTracker) close() {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for pid, n := range t.nodes {
		if !n.listed {
			windows.CloseHandle(n.handle)
		}
		delete(t.nodes, pid)
	}
	for _, n := range t.escapes {
		if n.handle != 0 {
			windows.CloseHandle(n.handle)
			n.handle = 0
		}
	}
}
