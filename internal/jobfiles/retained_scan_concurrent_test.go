package jobfiles

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func scanFixture(t *testing.T, kinds map[string]int) *Store {
	t.Helper()
	s := newFinalizationStore(t)
	for kind, n := range kinds {
		for i := 0; i < n; i++ {
			body := json.RawMessage(fmt.Sprintf(`{"kind":%q,"n":%d,"pad":%q}`, kind, i, strings.Repeat("x", 2048)))
			if err := s.Write(Job{ID: fmt.Sprintf("%s-%03d", kind, i), Kind: kind, State: StateDone, Body: body}); err != nil {
				t.Fatal(err)
			}
		}
	}
	return s
}

// Jobs of another kind being written during a scan or a list never fail it:
// the scan reports what it visited, bodies only for the kind it asked for.
func TestScanAndListSucceedWhileOtherKindsAreWritten(t *testing.T) {
	s := scanFixture(t, map[string]int{"alpha": 60, "beta": 60})
	stop := make(chan struct{})
	var writers sync.WaitGroup
	writers.Add(1)
	go func() {
		defer writers.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			job := Job{ID: fmt.Sprintf("beta-%03d", i%60), Kind: "beta", State: StateDone, Cause: fmt.Sprint(i)}
			if err := s.Write(job); err != nil {
				t.Errorf("writer: %v", err)
				return
			}
		}
	}()
	for round := 0; round < 15; round++ {
		withBody, foreign := 0, 0
		_, counts, err := s.ScanRetainedKind(context.Background(), "alpha", func(e RetainedEntry) error {
			if e.Problem != "" {
				t.Errorf("problem for %s: %s %v", e.ID, e.Problem, e.Err)
			}
			switch {
			case e.Job.Kind == "alpha" && len(e.Job.Body) > 0:
				withBody++
			case e.Job.Kind == "beta" && e.Job.Body == nil:
				foreign++
			}
			return nil
		})
		if err != nil {
			t.Fatalf("round %d: scan failed while another kind was written: %v", round, err)
		}
		// A kind's scan lists that kind's folders only: the beta jobs being written are never listed or opened.
		if withBody != 60 || foreign != 0 || counts.Listed != 60 {
			t.Fatalf("round %d: alpha with body %d, beta without %d, counts %+v", round, withBody, foreign, counts)
		}
		if jobs, err := s.List("alpha"); err != nil || len(jobs) != 60 {
			t.Fatalf("round %d: list: %d %v", round, len(jobs), err)
		}
		if jobs, err := s.ListRetainedStrict("alpha"); err != nil || len(jobs) != 60 {
			t.Fatalf("round %d: strict list: %d %v", round, len(jobs), err)
		}
	}
	close(stop)
	writers.Wait()
}

// A failed write of one job leaves the scans and lists of everything else working.
func TestScanAndListSucceedAfterAFailedWrite(t *testing.T) {
	s, _, fail, mu := failingStore(t)
	for i := 0; i < 5; i++ {
		if err := s.Write(Job{ID: fmt.Sprintf("ok-%d", i), Kind: "alpha", State: StateDone}); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	fail["bad"] = true
	mu.Unlock()
	if err := s.Write(Job{ID: "bad", Kind: "beta", State: StateDone}); err == nil {
		t.Fatal("the injected failure did not happen")
	}
	visited := 0
	if _, _, err := s.ScanRetainedKind(context.Background(), "alpha", func(e RetainedEntry) error { visited++; return nil }); err != nil || visited != 5 {
		t.Fatalf("scan after a failed write: %d %v", visited, err)
	}
	if jobs, err := s.List(""); err != nil || len(jobs) < 5 {
		t.Fatalf("list after a failed write: %d %v", len(jobs), err)
	}
	if _, err := s.ListArchived(""); err != nil {
		t.Fatalf("archived list after a failed write: %v", err)
	}
	if _, _, err := s.ListOrphanSidecars(10); err != nil {
		t.Fatalf("orphan list after a failed write: %v", err)
	}
}

// A job of another kind is read only as far as its envelope fields: damage in its body
// does not show in a scan of another kind, and does show in a scan that wants every body.
func TestScanReadsOnlyTheEnvelopeOfOtherKinds(t *testing.T) {
	s := scanFixture(t, map[string]int{"alpha": 1})
	name, err := s.files.Path(KindFolder("alpha") + "/beta-torn.json") // a job of another kind in alpha's folder (put there by hand)
	if err != nil {
		t.Fatal(err)
	}
	torn := `{"id":"beta-torn","kind":"beta","state":"done","owner":{},"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z","body":{"pad":"` + strings.Repeat("x", 40<<10) + `","cut off`
	// Longer than the first read, so the envelope fields are all that is read of it.
	if err = os.WriteFile(name, []byte(torn), 0o600); err != nil {
		t.Fatal(err)
	}
	var seen RetainedEntry
	if _, _, err = s.ScanRetainedKind(context.Background(), "alpha", func(e RetainedEntry) error {
		if e.ID == "beta-torn" {
			seen = e
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if seen.ID == "" || seen.Problem != "" || seen.Job.Kind != "beta" || seen.Job.Body != nil {
		t.Fatalf("header-only read of another kind: %+v", seen)
	}
	problems := 0
	if _, err = s.ScanRetained(context.Background(), func(e RetainedEntry) error {
		if e.ID == "beta-torn" && e.Problem == RetainedUnreadable {
			problems++
		}
		return nil
	}); err != nil || problems != 1 {
		t.Fatalf("a scan of every body must report the damage: %d %v", problems, err)
	}
	// The kept header-only entry must not answer a scan that wants the body.
	if _, _, err = s.ScanRetainedKind(context.Background(), "beta", func(e RetainedEntry) error {
		if e.ID == "beta-torn" && e.Problem != RetainedUnreadable {
			t.Errorf("kept header answered a scan that needs the body: %+v", e)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// notYetVisited names a job of the 3-job alpha fixture other than the first one a scan visits. A scan visits
// entries in directory order, which the filesystem decides (sorted on NTFS, newest first on Linux tmpfs, hash
// order on ext4), so a test that changes a file "after the listing" must pick one the scan has not reached yet.
func notYetVisited(first string) string {
	for _, id := range []string{"alpha-000", "alpha-001", "alpha-002"} {
		if id != first {
			return id
		}
	}
	return ""
}

// A file that vanishes after the listing is left out and counted, not a failure.
func TestScanLeavesOutAFileDeletedAfterTheListing(t *testing.T) {
	s := scanFixture(t, map[string]int{"alpha": 3})
	victim := ""
	var visited []string
	_, counts, err := s.ScanRetainedKind(context.Background(), "alpha", func(e RetainedEntry) error {
		visited = append(visited, e.ID)
		if victim == "" {
			victim = notYetVisited(e.ID)
			return s.files.Remove(KindFolder("alpha") + "/" + victim + ".json")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("scan with a deleted file: %v", err)
	}
	if counts.Gone != 1 || counts.Listed != 3 {
		t.Fatalf("counts: %+v (deleted %s, visited %v)", counts, victim, visited)
	}
	for _, id := range visited {
		if id == victim {
			t.Fatalf("deleted %s was still visited: %v", victim, visited)
		}
	}
}

// A file that moved to the archive after the listing is read from its new home.
func TestScanReadsAFileMovedAfterTheListing(t *testing.T) {
	s := scanFixture(t, map[string]int{"alpha": 3})
	victim := ""
	var archived []string
	_, counts, err := s.ScanRetainedKind(context.Background(), "alpha", func(e RetainedEntry) error {
		if e.Archived {
			archived = append(archived, e.ID)
		}
		if victim == "" {
			victim = notYetVisited(e.ID)
			return s.Archive(victim)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if counts.Moved != 1 || len(archived) != 1 || archived[0] != victim {
		t.Fatalf("moved file: counts %+v archived %v (moved %s)", counts, archived, victim)
	}
}

// Deleting a command job is not held by its output accounting: the quota is a disk cap
// counted from the retained jobs, and deleting the job frees it.
func TestDeleteIsNotHeldByChargedOutput(t *testing.T) {
	s := newFinalizationStore(t)
	cases := map[string]*seam.JobOutputCoverage{
		"charged": {Closed: true, ReservedBytes: 7, ReservedChunks: 1},
		"unknown": {Closed: true, UnobservedTail: true},
		"open":    {},
		"invalid": {Closed: true, RetainedBytes: 1},
	}
	for id, coverage := range cases {
		target := seam.JobTarget{JobID: seam.OpaqueID(id), JobAttemptID: "attempt"}
		coverage.JobTarget = target
		raw, err := json.Marshal(struct {
			Record seam.JobRecord `json:"record"`
		}{Record: seam.JobRecord{JobTarget: target, Output: coverage}})
		if err != nil {
			t.Fatal(err)
		}
		if err = s.Write(Job{ID: id, Kind: "command", State: StateDone, Body: raw}); err != nil {
			t.Fatal(err)
		}
		if err = s.files.WriteJSON(KindFolder("command")+"/"+id+LogExt, "output"); err != nil {
			t.Fatal(err)
		}
		if err = s.Delete(id, "operator"); err != nil {
			t.Fatalf("%s: delete held by output accounting: %v", id, err)
		}
		if _, err = s.Read(id); !IsMissing(err) {
			t.Fatalf("%s: still there: %v", id, err)
		}
		if ok, _ := s.exists(KindFolder("command") + "/" + id + LogExt); ok {
			t.Fatalf("%s: output log left behind", id)
		}
	}
	// A leftover log with no job record is removed by a repeat of the delete.
	if err := s.files.WriteJSON(KindFolder("command")+"/orphan"+LogExt, "evidence"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteOrphanSidecars("orphan", "operator"); err != nil {
		t.Fatalf("orphan log held: %v", err)
	}
	if ok, _ := s.exists(KindFolder("command") + "/orphan" + LogExt); ok {
		t.Fatal("orphan log left behind")
	}
}

// A goal's history sidecar moves with the job and goes with it.
func TestHistorySidecarFollowsArchiveAndDelete(t *testing.T) {
	s := newFinalizationStore(t)
	if err := s.Write(Job{ID: "goal", Kind: "goal", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteSidecar("goal", HistoryExt, "line"); err != nil {
		t.Fatal(err)
	}
	if err := s.Archive("goal"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.exists(s.archivedHome("goal", "goal") + "/goal" + HistoryExt); !ok {
		t.Fatal("history did not move with the archived job")
	}
	if err := s.Unarchive("goal"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.exists(KindFolder("goal") + "/goal" + HistoryExt); !ok {
		t.Fatal("history did not come back")
	}
	if err := s.Delete("goal", "operator"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.exists(KindFolder("goal") + "/goal" + HistoryExt); ok {
		t.Fatal("history left behind by the delete")
	}
}

// The INFO line of a write says how big the file is.
func TestJobFileWrittenLogsItsSize(t *testing.T) {
	s, logs, _, _ := failingStore(t)
	if err := s.Write(Job{ID: "sized", Kind: "alpha", State: StateDone, Body: json.RawMessage(`{"a":1}`)}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(s.files.Root() + "/" + KindFolder("alpha") + "/sized.json")
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("bytes=%d", info.Size()); !strings.Contains(logs.String(), "job file written") || !strings.Contains(logs.String(), want) {
		t.Fatalf("want %q in:\n%s", want, logs.String())
	}
}
