package dag

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func makeJunction(t *testing.T, link, target string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("junctions are a Windows feature")
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
}

func countLines(text, level, msg string) int {
	n := 0
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "level="+level) && strings.Contains(line, `msg="`+msg+`"`) {
			n++
		}
	}
	return n
}

// A checkout that cannot be removed is ERROR once, with its cause; the next
// passes over the same checkout say INFO "still stuck since"; once it goes,
// the record says removed.
func TestStuckRemovalIsErrorOnceThenStillStuckThenRecovered(t *testing.T) {
	f := newAgeFixture(t)
	path, _, _ := f.add("old-stuck", ageRun{run: "completed", task: "completed", attempt: "completed", ended: 48 * time.Hour})
	f.store.removeWorktree = func(context.Context, *slog.Logger, string, string) error {
		return errors.New("simulated: a file in the checkout is in use by another process")
	}
	f.sweep()
	f.sweep()
	text := f.logText.String()
	if n := countLines(text, "ERROR", "DAG worktree removal failed"); n != 1 {
		t.Fatalf("ERROR lines = %d, want 1:\n%s", n, text)
	}
	if n := countLines(text, "INFO", "DAG worktree removal still stuck"); n != 1 {
		t.Fatalf("still-stuck INFO lines = %d, want 1:\n%s", n, text)
	}
	run, _ := f.store.copyRun("old-stuck")
	wt := run.Tasks[0].Attempts[0].Worktree
	if wt.State != "cleanup_pending" || wt.StuckSince == "" || !strings.Contains(wt.Error, "in use by another process") || !exists(path) {
		t.Fatalf("stuck record = %+v exists=%v", wt, exists(path))
	}
	f.store.removeWorktree = nil
	f.sweep()
	if exists(path) || countLines(f.logText.String(), "INFO", "DAG worktree removal recovered") != 1 {
		t.Fatalf("not recovered: exists=%v\n%s", exists(path), f.logText.String())
	}
}

// A file held open makes git delete part of the checkout and drop its record
// (observed with git 2.52.0.windows.1): the half-tree is finished by the same
// call, or kept as cleanup_pending with the real cause and finished next pass.
func TestLockedFileHalfTreeIsTypedThenFinished(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("an open handle only blocks deletion on Windows")
	}
	f := newAgeFixture(t)
	path, _, _ := f.add("old-locked", ageRun{run: "completed", task: "completed", attempt: "completed", ended: 48 * time.Hour})
	if err := os.MkdirAll(filepath.Join(path, "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(path, "out", "running.exe")
	cleanupWrite(t, locked, "busy\n")
	handle, err := os.Open(locked) // no FILE_SHARE_DELETE: deleting it fails while open
	if err != nil {
		t.Fatal(err)
	}
	f.sweep()
	run, _ := f.store.copyRun("old-locked")
	wt := run.Tasks[0].Attempts[0].Worktree
	t.Logf("pass 1 with the file open: state=%s error=%q", wt.State, wt.Error)
	if wt.State != "cleanup_pending" || !strings.Contains(wt.Error, "worktree_remove_partial") && !strings.Contains(wt.Error, "being used by another process") {
		t.Fatalf("half-tree not typed: %+v", wt)
	}
	if countLines(f.logText.String(), "ERROR", "DAG worktree removal failed") != 1 {
		t.Fatalf("no ERROR for the stuck checkout:\n%s", f.logText.String())
	}
	_ = handle.Close()
	f.sweep()
	if exists(path) {
		t.Fatalf("leftover not finished after the file was closed")
	}
	if list := cleanupGit(t, f.base.Repo, "worktree", "list", "--porcelain"); strings.Contains(list, "old-locked") {
		t.Fatalf("git still lists it:\n%s", list)
	}
}

// A removal killed part way (shutdown, git's timeout) leaves a registered
// checkout missing tracked files. That is finished with --force; one with a
// real edit in it is still kept.
func TestHalfDeletedCheckoutIsFinishedButAnEditedOneIsKept(t *testing.T) {
	f := newAgeFixture(t)
	old := ageRun{run: "completed", task: "completed", attempt: "completed", ended: 48 * time.Hour}
	half, _, _ := f.add("old-half", old)
	edited, _, _ := f.add("old-half-edited", old)
	for _, id := range []string{"old-half", "old-half-edited"} {
		if err := f.store.mutate(seam.OpaqueID(id), func(r *runDoc) error {
			wt := r.Tasks[0].Attempts[0].Worktree
			wt.State, wt.StuckSince, wt.Error = "cleanup_pending", time.Now().UTC().Add(-6*time.Hour).Format(time.RFC3339Nano), "killed"
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{half, edited} {
		if err := os.Remove(filepath.Join(p, "base.txt")); err != nil {
			t.Fatal(err)
		}
	}
	cleanupWrite(t, filepath.Join(edited, ".gitignore"), "edited by a person\n")
	f.sweep()
	if exists(half) {
		t.Fatalf("half-deleted clean checkout kept:\n%s", f.logText.String())
	}
	if !exists(edited) || !strings.Contains(f.receipt(), "kept_dirty_count=1") {
		t.Fatalf("checkout with a real edit removed or not listed: exists=%v receipt=%s", exists(edited), f.receipt())
	}
}

// TestSweepTimingWith300Worktrees measures one pass over 300 old clean
// checkouts. Opt in with GORMLIN_WTSWEEP_TIMING=1 (it creates 300 worktrees).
func TestSweepTimingWith300Worktrees(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("GORMLIN_WTSWEEP_TIMING"))
	if n <= 0 {
		t.Skip("set GORMLIN_WTSWEEP_TIMING=300 to measure a pass over 300 worktrees")
	}
	f := newAgeFixture(t)
	setup := time.Now()
	paths := make([]string, 0, n)
	for i := 0; i < n; i++ {
		path, _, _ := f.add(fmt.Sprintf("old-%03d", i), ageRun{run: "completed", task: "completed", attempt: "completed", ended: 48 * time.Hour})
		paths = append(paths, path)
	}
	t.Logf("setup: %d worktrees in %s", n, time.Since(setup).Round(time.Millisecond))
	mark := f.logText.Len()
	started := time.Now()
	f.sweep()
	first := time.Since(started)
	t.Logf("git during the removing pass: %s", gitTimeByVerb(f.logText.String()[mark:]))
	started = time.Now()
	f.sweep()
	second := time.Since(started)
	for _, p := range paths {
		if exists(p) {
			t.Fatalf("kept %s", p)
		}
	}
	if left := cleanupGit(t, f.base.Repo, "worktree", "list", "--porcelain"); strings.Count(left, "worktree ") != 1 {
		t.Fatalf("git still lists worktrees:\n%s", left)
	}
	t.Logf("pass removing %d worktrees: %s; next pass with nothing to do: %s", n, first.Round(time.Millisecond), second.Round(time.Millisecond))
	t.Logf("receipt: %s", f.receipt())
}

// gitTimeByVerb sums the DEBUG "git invoked" lines: verb=count/total ms.
func gitTimeByVerb(text string) string {
	count, ms := map[string]int{}, map[string]int{}
	for _, line := range strings.Split(text, "\n") {
		if !strings.Contains(line, "msg=\"git invoked\"") {
			continue
		}
		var verb string
		var d int
		for _, field := range strings.Fields(line) {
			if v, ok := strings.CutPrefix(field, "verb="); ok {
				verb = v
			} else if v, ok := strings.CutPrefix(field, "duration_ms="); ok {
				d, _ = strconv.Atoi(v)
			}
		}
		count[verb]++
		ms[verb] += d
	}
	parts := []string{}
	for verb := range count {
		parts = append(parts, fmt.Sprintf("%s=%d/%dms", verb, count[verb], ms[verb]))
	}
	sort.Strings(parts)
	return strings.Join(parts, " ")
}
