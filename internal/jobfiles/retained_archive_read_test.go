package jobfiles

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The quota scan lists the hot home and then reads each file. One that moved into the archive in between used to be
// opened from there; it is named, counted and left unopened. A scan that does read the archive still follows it.
func TestHotScanSkipsAFileThatMovedIntoTheArchiveAfterItWasListed(t *testing.T) {
	s, _, _ := stampStore(t)
	for _, id := range []string{"stays", "moves"} {
		writeDone(t, s, id)
	}
	ctx := context.Background()
	listing, err := s.listRetained(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Archive("moves"); err != nil { // archived by the sweep after the scan listed the folder
		t.Fatal(err)
	}
	var visited []string
	var counts RetainedScanCounts
	err = s.visitRetained(ctx, listing, "command", false, func(e RetainedEntry) error {
		if e.Archived {
			t.Errorf("an archived envelope was opened by a hot scan: %s", e.ID)
		}
		visited = append(visited, e.ID)
		return nil
	}, &counts)
	if err != nil || len(visited) != 1 || visited[0] != "stays" || counts.ArchivedSkipped != 1 || counts.Moved != 0 {
		t.Fatalf("visited %v counts %+v err %v", visited, counts, err)
	}

	// The same race in a scan that reads both homes follows the file into the archive.
	if err = s.Unarchive("moves"); err != nil {
		t.Fatal(err)
	}
	listing, _ = s.listRetained(ctx)
	if err = s.Archive("moves"); err != nil {
		t.Fatal(err)
	}
	visited, counts = nil, RetainedScanCounts{}
	if err = s.visitRetained(ctx, listing, "command", true, func(e RetainedEntry) error { visited = append(visited, e.ID); return nil }, &counts); err != nil ||
		len(visited) != 2 || counts.Moved != 1 {
		t.Fatalf("a full scan lost the moved file: %v %+v %v", visited, counts, err)
	}
}

// A job of another kind comes back as its envelope fields only when it is larger than the header read: a goal or DAG file
// can be 16 MB and nobody asking for command jobs needs its body.
func TestReadRetainedKindReadsOnlyTheHeaderOfAnotherKind(t *testing.T) {
	s, _, _ := stampStore(t)
	big := []byte(`{"filler":"` + strings.Repeat("x", 100<<10) + `"}`)
	if err := s.Write(Job{ID: "kid", Kind: "child", State: StateDone, Body: big}); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(Job{ID: "cmd", Kind: "command", State: StateDone, Body: big}); err != nil {
		t.Fatal(err)
	}
	if err := s.Write(Job{ID: "tiny", Kind: "child", State: StateDone, Body: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"kid", "cmd", "tiny"} {
		if err := s.Archive(id); err != nil {
			t.Fatal(err)
		}
	}
	job, archived, hasBody, err := s.ReadRetainedKind("kid", "command")
	if err != nil || !archived || hasBody || job.Kind != "child" || job.State != StateDone || len(job.Body) != 0 {
		t.Fatalf("a large job of another kind: %+v archived=%v hasBody=%v %v", job.Kind, archived, hasBody, err)
	}
	if job, archived, hasBody, err = s.ReadRetainedKind("cmd", "command"); err != nil || !archived || !hasBody || job.Kind != "command" || len(job.Body) < 100<<10 {
		t.Fatalf("the kind asked for is read whole: %v %v %v", archived, hasBody, err)
	}
	if job, _, hasBody, err = s.ReadRetainedKind("tiny", "command"); err != nil || !hasBody || job.Kind != "child" {
		t.Fatalf("a small file is read whole: %v %v", hasBody, err)
	}
	if _, _, _, err = s.ReadRetainedKind("nope", "command"); !IsMissing(err) {
		t.Fatalf("a missing job: %v", err)
	}
}

// A restore stamps the envelope with the time it happened (the storage sweep leaves alone a job written after its cutoff).
func TestUnarchiveRecordsTheRestoreTimeOnTheEnvelope(t *testing.T) {
	s, clock, root := stampStore(t)
	writeDone(t, s, "a")
	if err := s.Archive("a"); err != nil {
		t.Fatal(err)
	}
	clock.now = clock.now.Add(10 * 24 * time.Hour)
	if err := s.Unarchive("a"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, "jobs", "a.json"))
	if err != nil {
		t.Fatal(err)
	}
	if d := info.ModTime().Sub(clock.now); d > time.Second || d < -time.Second {
		t.Fatalf("envelope modified at %v, want the restore time %v", info.ModTime(), clock.now)
	}
}
