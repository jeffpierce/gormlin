//go:build windows

package jobfiles

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// A Windows reader without delete sharing prevents replacement while its handle
// is open. Exercise the real file operations through the shared job owner.
func TestWindowsReadersDoNotPreventJobReplacement(t *testing.T) {
	files, err := filestore.New(t.TempDir(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	s := New(files, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, id := range []string{"active", "archived", "moving"} {
		if err := s.Write(Job{ID: id, Kind: "dag", State: StateDone}); err != nil {
			t.Fatal(err)
		}
		if err := s.WriteSidecar(id, ReviewExt, map[string]int{"revision": 0}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Archive("archived"); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	problems := make(chan error, 7)
	var wg sync.WaitGroup
	run := func(fn func(int) error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < 100; i++ {
				if err := fn(i); err != nil {
					problems <- err
					return
				}
			}
		}()
	}
	run(func(i int) error {
		return s.Write(Job{ID: "active", Kind: "dag", State: StateDone, Title: fmt.Sprint(i)})
	})
	run(func(i int) error {
		_, err := s.Read("active")
		if err != nil {
			return err
		}
		var sidecar map[string]int
		return s.ReadSidecar("active", ReviewExt, &sidecar)
	})
	run(func(i int) error {
		if err := s.Write(Job{ID: "archived", Kind: "dag", State: StateDone, Title: fmt.Sprint(i)}); err != nil {
			return err
		}
		return s.WriteSidecar("active", ReviewExt, map[string]int{"revision": i})
	})
	run(func(i int) error {
		jobs, err := s.ListArchived("dag")
		if err != nil {
			return err
		}
		for _, job := range jobs {
			if job.ID == "archived" {
				return nil
			}
		}
		return fmt.Errorf("archived job missing from observation: %+v", jobs)
	})
	run(func(i int) error {
		if err := s.Archive("moving"); err != nil {
			return err
		}
		return s.Unarchive("moving")
	})
	run(func(i int) error {
		job, _, err := s.ReadRetained("moving")
		if err != nil {
			return err
		}
		if job.ID != "moving" {
			return fmt.Errorf("retained job identity: %q", job.ID)
		}
		var sidecar map[string]int
		return s.ReadSidecar("moving", ReviewExt, &sidecar)
	})
	run(func(i int) error {
		if err := s.Write(Job{ID: "moving", Kind: "dag", State: StateDone, Title: fmt.Sprint(i)}); err != nil {
			return err
		}
		return s.WriteSidecar("moving", ReviewExt, map[string]int{"revision": i})
	})
	close(start)
	wg.Wait()
	close(problems)
	for err := range problems {
		t.Error(err)
	}
	if t.Failed() {
		return
	}
	// An unrelated external reader is not covered by Store.mu. Its error must
	// be returned promptly, and closing it must allow the same write to recover.
	file, err := os.Open(files.Root() + `\jobs\dag\active.json`)
	if err != nil {
		t.Fatal(err)
	}
	err = s.Write(Job{ID: "active", Kind: "dag", State: StateDone, Title: "recovered"})
	if closeErr := file.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err == nil {
		t.Fatal("replacement succeeded while an external Windows reader held the file")
	}
	if err := s.Write(Job{ID: "active", Kind: "dag", State: StateDone, Title: "recovered"}); err != nil {
		t.Fatalf("replacement after close: %v", err)
	}
	job, err := s.Read("active")
	if err != nil || job.Title != "recovered" {
		t.Fatalf("read after recovery: %+v, %v", job, err)
	}
}
