package jobfiles

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// holdRecorder keeps the longest jobs-home mutex hold logged for one site.
type holdRecorder struct {
	site         string
	max, lookups *atomic.Int64 // longest hold of site; longest envelope lookup pass (job sidecar list)
	rechecks     *atomic.Int64 // listings that looked an id up again because it moved meanwhile
}

func (h holdRecorder) Enabled(context.Context, slog.Level) bool { return true }
func (h holdRecorder) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "job sidecar list" {
		r.Attrs(func(a slog.Attr) bool {
			if a.Key == "lookup_us" && a.Value.Int64() > h.lookups.Load() {
				h.lookups.Store(a.Value.Int64())
			}
			if a.Key == "rechecked" && a.Value.Int64() > 0 {
				h.rechecks.Add(1)
			}
			return true
		})
		return nil
	}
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
	for site == h.site {
		old := h.max.Load()
		if held <= old || h.max.CompareAndSwap(old, held) {
			break
		}
	}
	return nil
}
func (h holdRecorder) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h holdRecorder) WithGroup(string) slog.Handler      { return h }

// The review book lists its runs while runs move between homes. Jeff's data has thousands of archived runs with a
// review file and few active ones; the listing checks each one's envelope. Those checks run outside the jobs-home
// mutex, so the listing holds it only to copy the set, and a run moved during the checks is checked again: every
// listing returns the stable active runs, never an archived one, and never fails.
func TestSidecarListingChecksEnvelopesOutsideTheMutexWhileRunsMove(t *testing.T) {
	root := t.TempDir()
	files, err := filestore.New(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"child", "command", "dag", "goal"} {
		for _, folder := range []string{KindFolder(kind), KindArchiveFolder(kind)} {
			dir, _ := files.Path(folder)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Archived runs written as files, as a restart finds them: the store knows nothing of them in memory.
	archived, _ := files.Path(KindArchiveFolder("dag"))
	for i := range 1000 {
		id := fmt.Sprintf("old-%04d", i)
		envelope, _ := json.Marshal(Job{ID: id, Kind: "dag", State: StateDone})
		if err := os.WriteFile(archived+"/"+id+".json", envelope, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(archived+"/"+id+ReviewExt, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var maxHeld, maxLookup, rechecks atomic.Int64
	s := New(files, slog.New(holdRecorder{site: "sidecar list " + ReviewExt, max: &maxHeld, lookups: &maxLookup, rechecks: &rechecks}))
	var stable []string
	for i := range 44 {
		stable = append(stable, fmt.Sprintf("run-%02d", i))
	}
	for _, id := range append(slices.Clone(stable), "moving") {
		if err := s.Write(Job{ID: id, Kind: "dag", State: StateDone}); err != nil {
			t.Fatal(err)
		}
		if err := s.WriteSidecar(id, ReviewExt, map[string]int{"n": 1}); err != nil {
			t.Fatal(err)
		}
	}
	start := make(chan struct{})
	problems := make(chan error, 64)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for range 15 {
			if err := s.Archive("moving"); err != nil {
				problems <- err
				return
			}
			if err := s.Unarchive("moving"); err != nil {
				problems <- err
				return
			}
		}
	}()
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for range 3 {
				ids, err := s.ListSidecars(ReviewExt)
				if err != nil {
					problems <- fmt.Errorf("listing during moves: %w", err)
					return
				}
				got := slices.DeleteFunc(ids, func(id string) bool { return id == "moving" })
				if !slices.Equal(got, stable) {
					problems <- fmt.Errorf("listing during moves returned %d runs (%v...), want the %d active ones", len(got), got[:min(3, len(got))], len(stable))
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	close(problems)
	for err := range problems {
		t.Error(err)
	}
	t.Logf("longest jobs-home mutex hold by the review listing: %d us; longest envelope lookup pass (held whole before): %d us; listings that rechecked a moved run: %d", maxHeld.Load(), maxLookup.Load(), rechecks.Load())
	if held := maxHeld.Load(); held > lockSlow.Microseconds() {
		t.Errorf("the review listing held the jobs-home mutex %d us (over %v)", held, lockSlow)
	}
}
