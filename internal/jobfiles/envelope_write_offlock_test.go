package jobfiles

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// Jeff, Sun 2026-11-29 14:22 PT: "jobs home lock held long while no jobs are running means you broke my shit,
// unfuck it". Every command (each exec call is one) writes its envelope several times, and every envelope write
// held the jobs-home mutex through its temp file write and its sync, so every other job read and write waited on
// the disk: that day's logs held 1,399 such holds over 50 ms, the longest 1.004 s. The write and the sync now run
// before the mutex is taken; only the rename that puts the file in place runs under it.

func TestEnvelopeWriteAndSyncRunWhileAnotherHolderHasTheJobsHomeMutex(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	dir, err := files.Path(KindFolder("command"))
	if err != nil {
		t.Fatal(err)
	}
	// Another holder (a slow reader, a placement) has the mutex. An envelope write that needed the mutex for its
	// file I/O could not even create its temp file until that holder let go.
	s.mu.Lock()
	done := make(chan error, 1)
	go func() {
		_, err := s.WriteIfAbsent(Job{ID: "cmd-1", Kind: "command", State: StateRunning, Title: "go build"})
		done <- err
	}()
	prepared := ""
	for deadline := time.Now().Add(10 * time.Second); prepared == "" && time.Now().Before(deadline); {
		if names, _ := filepath.Glob(filepath.Join(dir, ".cmd-1.json.*.tmp")); len(names) == 1 {
			if data, err := os.ReadFile(names[0]); err == nil && strings.Contains(string(data), `"go build"`) && strings.HasSuffix(string(data), "}\n") {
				prepared = names[0] // written whole and closed, while the mutex was held by someone else
				break
			}
		}
		time.Sleep(time.Millisecond)
	}
	s.mu.Unlock()
	if prepared == "" {
		t.Fatal("the envelope was not written while another holder had the jobs-home mutex: its write and sync still wait for the mutex")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	job, archived, err := s.ReadRetained("cmd-1")
	if err != nil || archived || job.Title != "go build" || job.State != StateRunning {
		t.Fatalf("after the rename the envelope is %+v archived=%v err=%v", job, archived, err)
	}
	assertNoTempFiles(t, dir)
}

// A write the mutex decides is not needed (the job already exists for a create, or the index already holds the
// envelope unchanged) leaves no prepared file behind.
func TestEnvelopeWriteNotNeededLeavesNoTempFile(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	dir, _ := files.Path(KindFolder("command"))
	job := Job{ID: "cmd-2", Kind: "command", State: StateDone, CreatedAt: time.Now().UTC()}
	if err := s.Write(job); err != nil {
		t.Fatal(err)
	}
	if wrote, err := s.WriteIfAbsent(job); err != nil || wrote {
		t.Fatalf("create of an existing job: wrote=%v err=%v", wrote, err)
	}
	if err := s.Write(job); err != nil { // unchanged: skipped
		t.Fatal(err)
	}
	job.State = StateFailed
	job.Cause = "exit 1"
	if err := s.Write(job); err != nil { // changed: written
		t.Fatal(err)
	}
	if got, _, err := s.ReadRetained("cmd-2"); err != nil || got.State != StateFailed || got.Cause != "exit 1" {
		t.Fatalf("replace: %+v err=%v", got, err)
	}
	assertNoTempFiles(t, dir)
}

// An archived job's envelope lives in its archive folder, not the active one the write prepares in: it is still
// replaced in place, and the prepared file is dropped.
func TestArchivedEnvelopeReplaceStaysInItsArchiveFolder(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, nil)
	job := Job{ID: "cmd-3", Kind: "command", State: StateDone, CreatedAt: time.Now().UTC()}
	if err := s.Write(job); err != nil {
		t.Fatal(err)
	}
	if err := s.Archive("cmd-3"); err != nil {
		t.Fatal(err)
	}
	job.Title = "renamed while archived"
	if err := s.Write(job); err != nil {
		t.Fatal(err)
	}
	got, archived, err := s.ReadRetained("cmd-3")
	if err != nil || !archived || got.Title != "renamed while archived" {
		t.Fatalf("archived replace: %+v archived=%v err=%v", got, archived, err)
	}
	active, _ := files.Path(KindFolder("command"))
	assertNoTempFiles(t, active)
	if _, err := os.Stat(filepath.Join(active, "cmd-3.json")); !os.IsNotExist(err) {
		t.Fatalf("an archived job's replace landed in the active folder too: %v", err)
	}
}

func assertNoTempFiles(t *testing.T, dir string) {
	t.Helper()
	if names, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(names) != 0 {
		t.Fatalf("temp files left behind: %v", names)
	}
}

// allHolds keeps every logged hold of the jobs-home mutex by site (Debug at 5 ms and up, Warn over 50 ms).
type allHolds struct {
	mu    *sync.Mutex
	holds map[string][]int64
}

func (h allHolds) Enabled(context.Context, slog.Level) bool { return true }
func (h allHolds) Handle(_ context.Context, r slog.Record) error {
	if r.Message != "jobs home lock held long" && r.Message != "jobs home lock held" {
		return nil
	}
	site, held := "", int64(0)
	r.Attrs(func(a slog.Attr) bool {
		switch a.Key {
		case "site":
			site = a.Value.String()
		case "lock_held_us":
			held = a.Value.Int64()
		}
		return true
	})
	h.mu.Lock()
	h.holds[site] = append(h.holds[site], held)
	h.mu.Unlock()
	return nil
}
func (h allHolds) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h allHolds) WithGroup(string) slog.Handler      { return h }

// A measurement, not a check: GORMLIN_MEASURE_LOCK_HOLDS=<folder on the disk to measure> writes command envelopes
// the way exec does (create running, then running with output, then done) and reports how long each write held
// the jobs-home mutex. Run it on this code and on the code before the change to compare.
func TestMeasureEnvelopeWriteMutexHolds(t *testing.T) {
	base := os.Getenv("GORMLIN_MEASURE_LOCK_HOLDS")
	if base == "" {
		t.Skip("set GORMLIN_MEASURE_LOCK_HOLDS to a folder to measure on")
	}
	root, err := os.MkdirTemp(base, "lockholds-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	files, err := filestore.New(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := allHolds{mu: &sync.Mutex{}, holds: map[string][]int64{}}
	s := New(files, slog.New(h))
	const commands = 200
	started := time.Now()
	for i := range commands {
		job := Job{ID: fmt.Sprintf("cmd-%04d", i), Kind: "command", State: StateRunning, Title: "measure", CreatedAt: time.Now().UTC()}
		if _, err := s.WriteIfAbsent(job); err != nil {
			t.Fatal(err)
		}
		job.Body = []byte(fmt.Sprintf(`{"output_bytes":%d}`, i))
		if err := s.Write(job); err != nil {
			t.Fatal(err)
		}
		job.State = StateDone
		if err := s.Write(job); err != nil {
			t.Fatal(err)
		}
	}
	elapsed := time.Since(started)
	writes := commands * 3
	t.Logf("%d envelope writes in %s (%.1f ms each, I/O included)", writes, elapsed.Round(time.Millisecond), float64(elapsed.Microseconds())/1000/float64(writes))
	sites := make([]string, 0, len(h.holds))
	for site := range h.holds {
		sites = append(sites, site)
	}
	slices.Sort(sites)
	for _, site := range sites {
		holds := h.holds[site]
		slices.Sort(holds)
		over50 := 0
		for _, held := range holds {
			if held > 50_000 {
				over50++
			}
		}
		t.Logf("site %q: %d of %d writes held the mutex 5 ms or more, %d over 50 ms, longest %.1f ms",
			site, len(holds), writes, over50, float64(holds[len(holds)-1])/1000)
	}
	if len(sites) == 0 {
		t.Logf("no write held the mutex 5 ms or more")
	}
}
