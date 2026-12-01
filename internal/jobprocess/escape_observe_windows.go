//go:build windows

package jobprocess

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

// escapeWatch keeps the observer's one-time notices about escapees.
type escapeWatch struct{ waitNoticed, scanFailed bool }

func (p *process) jobHandle() windows.Handle {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.job
}

// watchEscapes looks for descendants that left the job and logs each one the
// first time it is seen. Observer goroutine only.
func (p *process) watchEscapes(w *escapeWatch) {
	found, err := p.escapes.scan(p.jobHandle())
	if err != nil {
		if !w.scanFailed {
			w.scanFailed = true
			p.log.Warn("job escape check unavailable", append([]any{"module", "jobs", "pid", p.id.PID,
				"creation_token", p.id.CreationToken}, append(errorFields(err),
				"effect", "a descendant that leaves the job would not be seen or terminated with it")...)...)
		}
		return
	}
	if len(found) == 0 {
		return
	}
	described := make([]string, 0, len(found))
	for _, n := range found {
		described = append(described, n.describe())
	}
	p.log.Info("job descendant left the job; tracking it", "module", "jobs", "pid", p.id.PID,
		"creation_token", p.id.CreationToken, "escaped", described, "escaped_seen", p.escapes.seenCount(),
		"cause", "started by a member of this tree but not in its job object (a packaged app such as the Store pwsh or python, started by its alias or its real path, leaves every job)",
		"effect", "tracked by parent pid; the job is not reported ended while it runs, and termination ends it by handle")
}

// escapesEnded reports whether no escapee runs, scanning once more when none
// is known to, so the group's end is not claimed past a fresh escape.
func (p *process) escapesEnded(w *escapeWatch) bool {
	running := p.escapes.runningEscapes()
	if len(running) == 0 {
		p.watchEscapes(w)
		if running = p.escapes.runningEscapes(); len(running) == 0 {
			return true
		}
	}
	if !w.waitNoticed {
		w.waitNoticed = true
		p.log.Info("job own group ended; escaped descendants still running", "module", "jobs", "pid", p.id.PID,
			"creation_token", p.id.CreationToken, "escaped_running", names(running),
			"effect", "the job stays running until they end or it is terminated")
	}
	return false
}

func (t *escapeTracker) seenCount() int {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.seen
}

// fill records the escape facts on an exit; any escapee still running then is
// a survivor. It returns the same facts as log fields.
func (t *escapeTracker) fill(exit *seam.JobProcessExit) []any {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	seen := names(t.escapes)
	if more := t.seen - len(t.escapes); more > 0 {
		seen = append(seen, fmt.Sprintf("+%d more", more))
	}
	survived := append([]string(nil), t.survived...)
	for _, n := range t.runningLocked() {
		if !contains(survived, n.name()) {
			survived = append(survived, n.name())
		}
	}
	exit.EscapedSeen, exit.EscapedKilled, exit.EscapedSurvived = seen, append([]string(nil), t.killed...), survived
	return []any{"escaped_seen", t.seen, "escaped", seen, "escaped_killed", exit.EscapedKilled, "escaped_survived", survived,
		"escape_scans", t.scans, "escape_scan_us", t.scanTime.Microseconds(), "escape_tree_truncated", t.truncated}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// drainHolders names the escapees still running when the output drain timed
// out: they inherited the output pipes and are the likely holders.
func (p *process) drainHolders() string {
	_, _ = p.escapes.scan(p.jobHandle())
	return strings.Join(names(p.escapes.runningEscapes()), ",")
}
