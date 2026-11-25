package jobfiles

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"
)

// A second process start must list DAG runs and the newest command jobs from the saved set and the newest files,
// without building the index, and read a handful of the files, not all of them.
func TestFastListsDoNotBuildTheIndex(t *testing.T) {
	first, files, _ := activeSetStore(t, nil)
	if _, err := first.ListActiveEnvelopes(""); err != nil { // opens the saved set, as boot does
		t.Fatal(err)
	}
	base := time.Now().Add(-48 * time.Hour).UTC().Truncate(time.Second)
	write := func(id, kind, state string, created time.Time) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"note": id})
		if err := first.Write(Job{ID: id, Kind: kind, State: state, CreatedAt: created, UpdatedAt: created, Body: body}); err != nil {
			t.Fatal(err)
		}
		abs, err := files.Path(KindFolder(kind) + "/" + id + ".json")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(abs, created, created); err != nil {
			t.Fatal(err)
		}
	}
	write("c-running-old", "command", StateRunning, base)
	for i := 1; i <= 60; i++ {
		write(fmt.Sprintf("c-%03d", i), "command", StateDone, base.Add(time.Duration(i)*time.Minute))
		if i%7 == 0 {
			write(fmt.Sprintf("g-%03d", i), "goal", StateDone, base.Add(time.Duration(i)*time.Minute+time.Second))
		}
	}
	for i := 1; i <= 3; i++ {
		write(fmt.Sprintf("d-%d", i), TrackedDAGKind, StateDone, base.Add(time.Duration(i)*time.Hour))
	}
	if err := first.FlushActiveSet(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	s, _, logs := activeSetStore(t, files)
	indexBuilt := func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.active != nil
	}

	dags, err := s.ListKindFast(TrackedDAGKind)
	if err != nil {
		t.Fatal(err)
	}
	if dags.Source != "set" || !dags.Complete || len(dags.Jobs) != 3 || dags.Jobs[0].Body == nil {
		t.Fatalf("dag fast list: source %q complete %v rows %d", dags.Source, dags.Complete, len(dags.Jobs))
	}

	newest, err := s.ListNewestFast("command", 5)
	if err != nil {
		t.Fatal(err)
	}
	if newest.Source != "recent" || newest.Complete {
		t.Fatalf("newest: source %q complete %v (cause %q)", newest.Source, newest.Complete, newest.Cause)
	}
	have := map[string]bool{}
	for _, job := range newest.Jobs {
		have[job.ID] = true
		if job.Kind != "command" || job.Body == nil {
			t.Fatalf("newest returned %s kind %s body %v", job.ID, job.Kind, job.Body != nil)
		}
	}
	for _, id := range []string{"c-060", "c-059", "c-058", "c-057", "c-056", "c-running-old"} {
		if !have[id] {
			t.Fatalf("newest fast list lacks %s: %v", id, have)
		}
	}
	if newest.Opened > 15 || newest.Listed != 60+1 { // the command folder only: goal and dag files are not listed
		t.Fatalf("newest opened %d of %d files; want a handful", newest.Opened, newest.Listed)
	}
	if indexBuilt() {
		t.Fatalf("a fast list built the full index\n%s", logs.String())
	}
	if logs.count("jobs index built") != 0 {
		t.Fatal("the index was built")
	}

	served := map[string]struct{}{}
	for id := range have {
		served[id] = struct{}{}
	}
	missing, indexed, err := s.ConfirmAgainstIndex("command", served)
	if err != nil {
		t.Fatal(err)
	}
	if indexed != 61 || len(missing) != 55 {
		t.Fatalf("confirm: index holds %d command jobs, %d unserved; want 61 and 55", indexed, len(missing))
	}
	again, err := s.ListNewestFast("command", 5)
	if err != nil || again.Source != "index" || len(again.Jobs) != 61 {
		t.Fatalf("after the index: source %q rows %d err %v", again.Source, len(again.Jobs), err)
	}
}

// Without a trusted saved set the fast lists fall back to the index and say why.
func TestFastListFallsBackWithoutASet(t *testing.T) {
	s, _, _ := activeSetStore(t, nil)
	if err := s.Write(Job{ID: "d-1", Kind: TrackedDAGKind, State: StateDone, CreatedAt: time.Now(), Body: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	// The write above changed an envelope before the set was opened, so the saved set cannot be trusted.
	got, err := s.ListKindFast(TrackedDAGKind)
	if err != nil || got.Source != "index" || len(got.Jobs) != 1 {
		t.Fatalf("fallback: source %q rows %d err %v", got.Source, len(got.Jobs), err)
	}
}
