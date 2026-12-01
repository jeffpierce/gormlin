//go:build windows

package jobprocess

import (
	"fmt"
	"sync"
	"time"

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
	// retired holds the creation time of members dropped after they ended.
	// While any handle keeps an ended process's object, the walk still lists
	// it under its parent; it is the same process, not a new child.
	retired map[uint32]int64
	rejects []string // walk matches that were not the parent's child, to be logged
}

// maxRejectsPending bounds the rejected matches kept until they are logged.
const maxRejectsPending = 8

// newEscapeTracker roots the tree at the job root. The caller still holds the
// root's own handle, so pid names exactly that process here.
func newEscapeTracker(pid uint32) *escapeTracker {
	t := &escapeTracker{nodes: map[uint32]*treeNode{}, retired: map[uint32]int64{}}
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
	children, err := listChildren()
	if err != nil {
		return nil, err
	}
	t.pruneRetired(children)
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
			n := t.verifiedChild(parent, c)
			if n == nil {
				continue
			}
			// An ended process is in no job's list any more, so whether it left
			// this one cannot be told, and it cannot be ended. It is kept only
			// to match the children it started; those are judged themselves.
			n.escaped = !inJob(n.handle, job) && n.running()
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
		t.retired[n.pid] = n.created
		if !n.listed && !n.pinned {
			windows.CloseHandle(n.handle)
		}
	}
	return found, nil
}

// verifiedChild opens the walk's child c of parent and keeps it only if the
// opened process is that child: the walk is stale by now, and a pid it names
// may since belong to an unrelated process, which must never be ended. The
// parent's handle is held, so its pid names it alone; a process created after
// it and naming it as parent is its child.
func (t *escapeTracker) verifiedChild(parent *treeNode, c procEntry) *treeNode {
	n := openNode(c.pid, parent.pid, c.image, parent.depth+1)
	if n == nil {
		return nil // ended since the walk, or not ours to open
	}
	if created, ok := t.retired[n.pid]; ok && created == n.created {
		windows.CloseHandle(n.handle) // an ended member already matched
		return nil
	}
	_, ppid, ok := processParent(n.handle)
	switch {
	case !ok || ppid != parent.pid:
		if len(t.rejects) < maxRejectsPending {
			t.rejects = append(t.rejects, fmt.Sprintf("%s<-%d is not its child (its parent is %d)", n.name(), parent.pid, ppid))
		}
	case n.created < parent.created:
		// older than the parent: a child of an earlier holder of the parent's pid
	default:
		return n
	}
	windows.CloseHandle(n.handle)
	return nil
}

// pruneRetired forgets ended members the walk no longer lists: their process
// object is gone, and a later process with their pid has another creation time.
func (t *escapeTracker) pruneRetired(children map[uint32][]procEntry) {
	if len(t.retired) == 0 {
		return
	}
	listed := make(map[uint32]bool, len(children)*2)
	for _, list := range children {
		for _, c := range list {
			listed[c.pid] = true
		}
	}
	for pid := range t.retired {
		if !listed[pid] {
			delete(t.retired, pid)
		}
	}
}

// takeRejectsLocked returns the rejected walk matches not yet logged.
func (t *escapeTracker) takeRejectsLocked() []string {
	out := t.rejects
	t.rejects = nil
	return out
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
