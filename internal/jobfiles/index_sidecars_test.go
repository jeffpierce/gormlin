package jobfiles

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestMarkInterruptedRewritesOnlyRunningJobsWithTheirBodies(t *testing.T) {
	store, _, _ := indexFixture(t, 40)
	n, err := store.MarkInterrupted()
	if err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("no job was marked interrupted")
	}
	// Kinds cycle command, dag, goal, child; states cycle done, running, failed.
	// i=7 is a running child; i=1 is a running dag, which is left alone.
	job, err := store.Read("job-00007")
	if err != nil || job.State != StateInterrupted || !strings.Contains(job.Cause, "Gormlin stopped while this job was running") {
		t.Fatalf("running child = %+v %v", job, err)
	}
	var body map[string]any
	if err := json.Unmarshal(job.Body, &body); err != nil || body["n"].(float64) != 7 {
		t.Fatalf("body was not kept: %s %v", job.Body, err)
	}
	if dag, _ := store.Read("job-00001"); dag.State != StateRunning {
		t.Fatalf("a dag envelope was rewritten: %s", dag.State)
	}
}

// listSidecarsByStat is the answer ListSidecars gave before the cached set.
func listSidecarsByStat(t *testing.T, s *Store, ext string) []string {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	names, err := s.files.List(Folder, ".json")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, name := range names {
		id := strings.TrimSuffix(name, ".json")
		if _, err := s.jobFolderLocked(id); err != nil {
			t.Fatal(err)
		}
		home, err := s.uniqueLocked(id, ext)
		if err != nil {
			t.Fatal(err)
		}
		if home != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

func TestSidecarSetFollowsWritesMovesAndDeletes(t *testing.T) {
	store, _, _ := indexFixture(t, 60)
	check := func(step string) {
		t.Helper()
		got, err := store.ListSidecars(ReviewExt)
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		want := listSidecarsByStat(t, store, ReviewExt)
		if len(got) != len(want) || (len(got) > 0 && !reflect.DeepEqual(got, want)) {
			t.Fatalf("%s: ListSidecars = %v, stat answer = %v", step, got, want)
		}
	}
	check("empty")
	for _, id := range []string{"job-00001", "job-00002", "job-00005"} {
		if err := store.WriteSidecar(id, ReviewExt, map[string]int{"n": 1}); err != nil {
			t.Fatal(err)
		}
	}
	check("after writes")
	if err := store.Delete("job-00002", "test"); err != nil { // state done (2%3==2 is failed)
		t.Fatal(err)
	}
	check("after delete")
	if err := store.Archive("job-00005"); err != nil { // a failed dag job
		t.Fatal(err)
	}
	check("after archive")
	if err := store.Unarchive("job-00005"); err != nil {
		t.Fatal(err)
	}
	check("after unarchive")
	ids, _ := store.ListSidecars(ReviewExt)
	if !reflect.DeepEqual(ids, []string{"job-00001", "job-00005"}) {
		t.Fatalf("final = %v", ids)
	}
	// A sidecar made through the path hand-out (WithSidecarPath) is listed.
	if err := store.WithSidecarPath("job-00008", ReviewExt, func(abs string) error {
		return os.WriteFile(abs, []byte("{}"), 0o600)
	}); err != nil {
		t.Fatal(err)
	}
	check("after path write")
}
