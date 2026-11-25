//go:build windows

package jobfiles

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// bigSidecar is a review-sized sidecar: its fill is one letter repeated, chosen by the revision, so a read that saw
// a mix of two versions decodes to a fill that does not match its revision.
type bigSidecar struct {
	Revision int    `json:"revision"`
	Fill     string `json:"fill"`
}

func bigSidecarAt(rev int) bigSidecar {
	return bigSidecar{Revision: rev, Fill: strings.Repeat(string(rune('a'+rev%26)), 4<<20)}
}

// lineCounter counts log lines with message msg (and, when site is set, that site).
type lineCounter struct {
	msg, site string
	n         *atomic.Int64
}

func (h lineCounter) Enabled(context.Context, slog.Level) bool { return true }
func (h lineCounter) Handle(_ context.Context, r slog.Record) error {
	if r.Message != h.msg {
		return nil
	}
	matched := h.site == ""
	r.Attrs(func(a slog.Attr) bool {
		matched = matched || (a.Key == "site" && a.Value.String() == h.site)
		return true
	})
	if matched {
		h.n.Add(1)
	}
	return nil
}
func (h lineCounter) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h lineCounter) WithGroup(string) slog.Handler      { return h }

// A review load reads multi-megabyte sidecars outside the jobs-home mutex while the same sidecar is replaced and
// another run's job and sidecar move between homes. On Windows the replace-rename is refused while the reader's
// handle is open; the writer's bounded retry must absorb that, every read must decode one whole version, and the
// read must never hold the mutex long (it holds it only for the placement).
func TestWindowsSidecarReadOutsideLockRacesReplaceAndMove(t *testing.T) {
	var longReads, replaceWaits atomic.Int64
	files, err := filestore.New(t.TempDir(), slog.New(lineCounter{msg: "filestore replace waited for a reader of the old file", n: &replaceWaits}))
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, slog.New(lineCounter{msg: "jobs home lock held long", site: "sidecar read " + ReviewExt, n: &longReads}))
	for _, id := range []string{"replaced", "moving"} {
		if err := s.Write(Job{ID: id, Kind: "dag", State: StateDone}); err != nil {
			t.Fatal(err)
		}
		if err := s.WriteSidecar(id, ReviewExt, bigSidecarAt(0)); err != nil {
			t.Fatal(err)
		}
	}
	start := make(chan struct{})
	problems := make(chan error, 8)
	var wg sync.WaitGroup
	run := func(rounds int, fn func(int) error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 1; i <= rounds; i++ {
				if err := fn(i); err != nil {
					problems <- err
					return
				}
			}
		}()
	}
	read := func(id string) error {
		var got bigSidecar
		if err := s.ReadSidecar(id, ReviewExt, &got); err != nil {
			return fmt.Errorf("read %s: %w", id, err)
		}
		if want := bigSidecarAt(got.Revision).Fill; len(got.Fill) != len(want) || got.Fill[0] != want[0] || got.Fill[len(got.Fill)-1] != want[0] {
			return fmt.Errorf("read %s: revision %d decoded with a fill of another version", id, got.Revision)
		}
		return nil
	}
	for range 2 {
		run(40, func(int) error { return read("replaced") })
		run(40, func(int) error { return read("moving") })
	}
	run(20, func(i int) error { return s.WriteSidecar("replaced", ReviewExt, bigSidecarAt(i)) })
	run(20, func(int) error {
		if err := s.Archive("moving"); err != nil {
			return err
		}
		return s.Unarchive("moving")
	})
	close(start)
	wg.Wait()
	close(problems)
	for err := range problems {
		t.Error(err)
	}
	if n := longReads.Load(); n != 0 {
		t.Errorf("sidecar reads held the jobs-home mutex over %v %d times", lockSlow, n)
	}
	// The writer's own hold of the mutex through write+sync drains readers before its rename, so the loop above
	// rarely overlaps a rename with an open read handle. Make the overlap certain: hold a reader's handle (the same
	// share-delete open readSidecarFile uses) across one replace; the replace must wait it out, not fail.
	racedBefore := replaceWaits.Load()
	reader, err := openExactEnvelope(files.Root() + `\jobs\dag\replaced` + ReviewExt)
	if err != nil {
		t.Fatal(err)
	}
	wrote := make(chan error, 1)
	go func() { wrote <- s.WriteSidecar("replaced", ReviewExt, bigSidecar{Revision: 21, Fill: "v"}) }() // small: renames at once
	time.Sleep(100 * time.Millisecond)                                                                  // inside the writer's 200 ms retry budget
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-wrote; err != nil {
		t.Fatalf("replace while a reader held the sidecar open: %v", err)
	}
	if replaceWaits.Load() == racedBefore {
		t.Error("the replace did not report waiting for the open reader")
	}
	var last bigSidecar
	if err := s.ReadSidecar("replaced", ReviewExt, &last); err != nil || last.Revision != 21 {
		t.Fatalf("after the race: revision %d, %v", last.Revision, err)
	}
}
