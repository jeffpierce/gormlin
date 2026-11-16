package jobfiles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// TestRetainedScanFollowsWrites scans while writers replace, archive and
// restore jobs, then checks that a scan shows exactly what was written last,
// opens nothing that did not change, and sees a file another process wrote.
func TestRetainedScanFollowsWrites(t *testing.T) {
	ctx := context.Background()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := New(files, nil)
	const jobs = 40
	for i := 0; i < jobs; i++ {
		if err = store.Write(Job{ID: fmt.Sprintf("job-%02d", i), Kind: "synthetic", State: StateDone, Title: "v0"}); err != nil {
			t.Fatal(err)
		}
	}
	scan := func() (map[string]RetainedEntry, RetainedScanCounts, error) {
		seen := map[string]RetainedEntry{}
		_, counts, err := store.ScanRetainedKind(ctx, "synthetic", func(entry RetainedEntry) error {
			seen[entry.ID] = entry
			return nil
		})
		return seen, counts, err
	}
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if _, _, err := scan(); err != nil && !errors.Is(err, ErrRetainedChanged) && !errors.Is(err, ErrWriteUnconfirmed) {
					t.Error(err)
					return
				}
			}
		}()
	}
	var writers sync.WaitGroup
	for w := 0; w < 2; w++ {
		writers.Add(1)
		go func(w int) {
			defer writers.Done()
			for round := 1; round <= 25; round++ {
				id := fmt.Sprintf("job-%02d", (round*7+w)%jobs)
				if err := store.Write(Job{ID: id, Kind: "synthetic", State: StateDone, Title: fmt.Sprintf("w%d-r%d", w, round)}); err != nil {
					t.Error(err)
					return
				}
				if round%5 == 0 {
					if err := store.Archive(id); err != nil {
						t.Error(err)
						return
					}
					if err := store.Unarchive(id); err != nil {
						t.Error(err)
						return
					}
				}
			}
		}(w)
	}
	writers.Wait()
	close(stop)
	wg.Wait()

	seen, _, err := scan()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < jobs; i++ {
		id := fmt.Sprintf("job-%02d", i)
		current, err := store.Read(id)
		if err != nil || seen[id].Job.Title != current.Title || seen[id].Archived || len(seen[id].Job.Body) != len(current.Body) {
			t.Fatalf("%s: scan shows %+v, the file holds %+v (%v)", id, seen[id], current, err)
		}
	}
	if _, counts, err := scan(); err != nil || counts.Read != 0 || counts.Kept != jobs {
		t.Fatalf("an unchanged inventory was opened again: %+v %v", counts, err)
	}

	// Another process rewrites one file and damages another.
	external, _ := json.Marshal(Job{ID: "job-03", Kind: "synthetic", State: StateFailed, Title: "written elsewhere"})
	path, _ := files.Path(Folder + "/job-03.json")
	if err = os.WriteFile(path, external, 0o600); err != nil {
		t.Fatal(err)
	}
	seen, counts, err := scan()
	if err != nil || seen["job-03"].Job.Title != "written elsewhere" || counts.Read != 1 {
		t.Fatalf("an outside write was not read: %+v %+v %v", seen["job-03"], counts, err)
	}
	damaged, _ := files.Path(Folder + "/job-04.json")
	if err = os.WriteFile(damaged, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if seen, _, err = scan(); err != nil || seen["job-04"].Problem != RetainedUnreadable {
		t.Fatalf("an outside damage was not reported: %+v %v", seen["job-04"], err)
	}
}
