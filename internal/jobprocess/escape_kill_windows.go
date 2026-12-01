//go:build windows

package jobprocess

import (
	"time"

	"golang.org/x/sys/windows"
)

// escapeKillWait bounds how long termination waits to confirm escapees ended.
const escapeKillWait = time.Second

// escapeOutcome is one termination's effect on the tree's escapees.
type escapeOutcome struct {
	seen             int
	killed, survived []string
	rejected         []string // walk matches that were not a member's child
	scanErr          error
}

// terminate ends the escapees around endGroup, which terminates the job's own
// group: escapees first, deepest first, so children go before the members
// that started them; then, after endGroup, any escapee started meanwhile. It
// then waits, bounded, to confirm each one ended. The caller holds p.mu.
func (t *escapeTracker) terminate(job windows.Handle, endGroup func()) escapeOutcome {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out escapeOutcome
	var targets []*treeNode
	hit := func() {
		if _, err := t.scanLocked(job); err != nil {
			out.scanErr = err
		}
		for _, n := range t.runningLocked() {
			if n.pinned {
				continue
			}
			n.pinned = true
			_ = windows.TerminateProcess(n.handle, 1)
			targets = append(targets, n)
		}
	}
	hit()
	endGroup()
	hit()
	deadline := time.Now().Add(escapeKillWait)
	for _, n := range targets {
		wait := max(time.Until(deadline), 0)
		if r, err := windows.WaitForSingleObject(n.handle, uint32(wait.Milliseconds())); err == nil && r == windows.WAIT_OBJECT_0 {
			out.killed = append(out.killed, n.name())
		} else {
			out.survived = append(out.survived, n.name())
		}
		n.pinned = false
		if t.nodes[n.pid] != n && !n.listed {
			windows.CloseHandle(n.handle) // dropped by a scan while pinned
		}
	}
	t.killed = append(t.killed, out.killed...)
	t.survived = append(t.survived, out.survived...)
	out.seen = t.seen
	out.rejected = t.takeRejectsLocked()
	return out
}

// terminateWithEscapes runs endGroup inside the escapee termination and
// returns the receipt for both, to be logged after p.mu is released.
func (p *process) terminateWithEscapes(endGroup func()) func() {
	if p.escapes == nil {
		endGroup()
		return func() {}
	}
	out := p.escapes.terminate(p.job, endGroup)
	return func() {
		p.logRejects(out.rejected)
		base := []any{"module", "jobs", "pid", p.id.PID, "creation_token", p.id.CreationToken,
			"escaped_seen", out.seen, "escaped_killed", out.killed, "escaped_survived", out.survived}
		if out.scanErr != nil {
			p.log.Error("job escape check failed at termination", append(append(base, errorFields(out.scanErr)...),
				"effect", "descendants that left the job, if any, may not have been terminated")...)
		}
		switch {
		case len(out.survived) > 0:
			p.log.Error("job escaped descendants survived termination", append(base,
				"cause", "they left the job object, so job termination cannot reach them, and terminating them by handle did not end them within "+escapeKillWait.String(),
				"effect", "they keep running outside the job; it is not reported ended while they run")...)
		case len(out.killed) > 0:
			p.log.Info("job escaped descendants terminated", append(base,
				"cause", "they had left the job object (a packaged app such as the Store pwsh or python, started by its alias or its real path, leaves every job)",
				"effect", "terminated by handle, children first, and confirmed ended")...)
		}
	}
}
