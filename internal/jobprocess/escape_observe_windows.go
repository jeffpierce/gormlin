//go:build windows

package jobprocess

import (
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

// escapeWatch keeps the observer's one-time notices about escapees.
type escapeWatch struct {
	waitNoticed  bool
	scanFailures int
	scanStarted  time.Time
	scanWarned   bool
}

func (p *process) jobHandle() windows.Handle {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.job
}

// watchEscapes looks for descendants that left the job and logs each one the
// first time it is seen. Observer goroutine only.
func (p *process) watchEscapes(w *escapeWatch) {
	found, err := p.escapes.scan(p.jobHandle())
	p.logRejects(p.escapes.takeRejects())
	p.recordEscapeScan(w, time.Now(), err)
	if err != nil {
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

// A successful scan, even one that finds no escapes, ends the streak.
func (p *process) recordEscapeScan(w *escapeWatch, now time.Time, err error) {
	fields := []any{"module", "jobs", "pid", p.id.PID, "creation_token", p.id.CreationToken}
	if err == nil {
		if w.scanWarned {
			p.log.Info("job escape check recovered", append(fields, "failures", w.scanFailures)...)
		}
		w.scanFailures, w.scanStarted, w.scanWarned = 0, time.Time{}, false
		return
	}
	if w.scanFailures == 0 {
		w.scanStarted = now
	}
	w.scanFailures++
	fields = append(fields, errorFields(err)...)
	fields = append(fields, "failures", w.scanFailures,
		"effect", "a descendant that leaves the job would not be seen or terminated with it")
	if !w.scanWarned && (w.scanFailures >= 3 || now.Sub(w.scanStarted) >= 30*time.Second) {
		w.scanWarned = true
		p.log.Warn("job escape check unavailable", fields...)
		return
	}
	p.log.Info("job escape check failed", fields...)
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

// terminationSurvivors says the cancel confirmation bound has elapsed for
// at least one escapee. It is not proof the whole tree is empty.
func (t *escapeTracker) terminationSurvivors() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.survived) > 0
}

// logRejects records walk matches dropped because the opened process was not
// the tree member's child: its pid was reused after the walk listed it.
func (p *process) logRejects(rejected []string) {
	if len(rejected) > 0 {
		p.log.Debug("job escape check skipped a process that is not a tree member's child", "module", "jobs", "pid", p.id.PID,
			"creation_token", p.id.CreationToken, "rejected", rejected,
			"cause", "the process walk named it under a member, but the process opened by that pid names another parent (the pid was reused after the walk)",
			"effect", "not tracked and never terminated as an escapee")
	}
}

// escapeScanDue reports whether the observer looks for escapees on this 25 ms
// tick: every tick for the first 2 s, then on the census cadence (250 ms to
// 10 s, then 2 s). Residual window: an escapee is only found while it or a
// tracked ancestor's process object exists. A middle process that leaves the
// job, starts a child and is gone within one interval (and whose parent has
// closed its handle) leaves that child unreachable by parent pid: such a child
// is neither reported nor terminated. The fast start covers the usual case, a
// launcher that hands off and exits within its first second. A child launched
// after the fast window can outlive cancel if the ancestry disappears before
// the next scan.
func escapeScanDue(tick int) bool {
	return tick < 80 || tick%censusTicks(tick) == 0
}

func (t *escapeTracker) takeRejects() []string {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.takeRejectsLocked()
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
