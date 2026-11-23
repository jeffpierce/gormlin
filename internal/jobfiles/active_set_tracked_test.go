package jobfiles

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func childBody(t *testing.T, origin string, input string, tail int) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(struct {
		Admission map[string]string `json:"admission"`
		Command   map[string]string `json:"command"`
		Results   []string          `json:"results,omitempty"`
	}{map[string]string{"work_origin_id": origin}, map[string]string{"input": input}, []string{strings.Repeat("r", tail)}})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Finished children stay in the saved set, so a restart lists every child
// without reading the jobs folder, and the listing is what List(child) lists.
func TestTrackedKindListsFinishedChildrenFromTheFileWithoutAFullBuild(t *testing.T) {
	s, files, _ := activeSetStore(t, nil)
	states := map[string]string{"c1": StateDone, "c2": StateRunning, "c3": StateFailed, "c4": StateInterrupted, "c5": StateCancelled}
	for id, state := range states {
		if err := s.Write(Job{ID: id, Kind: "child", State: state, CreatedAt: time.Now().UTC(), Body: childBody(t, id, "go", 10)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Write(Job{ID: "cmd", Kind: "command", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListTrackedEnvelopes("command"); err == nil {
		t.Fatal("a kind that is not tracked was listed from the set")
	}
	// Before the set is opened the file is behind, so the first list rebuilds it.
	if _, err := s.ListTrackedEnvelopes("child"); err != nil {
		t.Fatal(err)
	}
	// A change after it is opened reaches the file.
	if err := s.Write(Job{ID: "c1", Kind: "child", State: StateFailed, CreatedAt: time.Now().UTC(), Body: childBody(t, "c1", "go", 10)}); err != nil {
		t.Fatal(err)
	}
	states["c1"] = StateFailed
	assertAllViews(t, "tracked", s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, _, logs := activeSetStore(t, files)
	got, err := s2.ListTrackedEnvelopes("child")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(states) {
		t.Fatalf("%d children listed, want %d", len(got), len(states))
	}
	for _, job := range got {
		if job.Body != nil || job.State != states[job.ID] {
			t.Fatalf("%s: state %q body %v, want %q without a body", job.ID, job.State, job.Body != nil, states[job.ID])
		}
	}
	if n := logs.count("jobs index built"); n != 0 {
		t.Fatalf("the jobs folder was read (%d index builds) to list tracked children", n)
	}
	if line := logs.logLine(t, "jobs active set loaded"); line == nil || line["source"] != "file" {
		t.Fatalf("set not loaded from its file: %v", line)
	}
	active, err := s2.ListActiveEnvelopes("child")
	if err != nil || len(active) != 2 {
		t.Fatalf("unfinished children: %v %v (want c2, c4)", active, err)
	}
	full, err := s2.ListEnvelopes("child") // the full index
	if err != nil || len(full) != len(got) {
		t.Fatalf("full index lists %d children, the set %d (%v)", len(full), len(got), err)
	}
}

func TestReadBodyHeadStopsAtTheFirstOtherFieldAndReadsLittle(t *testing.T) {
	s, _, _ := activeSetStore(t, nil)
	if err := s.Write(Job{ID: "big", Kind: "child", State: StateDone, Body: childBody(t, "o1", strings.Repeat("p", 3000), 2<<20)}); err != nil {
		t.Fatal(err)
	}
	head, n, err := s.ReadBodyHead("big", "admission", "command")
	if err != nil {
		t.Fatal(err)
	}
	var adm map[string]string
	var cmd map[string]string
	if json.Unmarshal(head["admission"], &adm) != nil || adm["work_origin_id"] != "o1" ||
		json.Unmarshal(head["command"], &cmd) != nil || len(cmd["input"]) != 3000 {
		t.Fatalf("head = %s", head)
	}
	if n > 64<<10 {
		t.Fatalf("read %d bytes of a 2 MB file to get its first two fields", n)
	}
	// A field that is not among the leading ones is not found; the caller reads the whole job.
	head, _, err = s.ReadBodyHead("big", "results")
	if err != nil || len(head) != 0 {
		t.Fatalf("results is not a leading field: %s %v", head, err)
	}
	if _, _, err = s.ReadBodyHead("absent", "admission"); !IsMissing(err) {
		t.Fatalf("a job that is not there: %v", err)
	}
	whole, err := s.Read("big")
	if err != nil {
		t.Fatal(err)
	}
	var full struct {
		Admission map[string]string `json:"admission"`
	}
	if json.Unmarshal(whole.Body, &full) != nil || full.Admission["work_origin_id"] != adm["work_origin_id"] {
		t.Fatalf("the head and the whole job disagree: %v vs %v", adm, full.Admission)
	}
}

// ListUnfinished and CountActive of an unfinished state answer from the set
// (no full build), and give what List does once the index exists.
func TestListUnfinishedAndCountActiveDoNotBuildTheIndex(t *testing.T) {
	s, files, _ := activeSetStore(t, nil)
	for i, state := range []string{StateRunning, StateHeld, StateDone, StateInterrupted, StateFailed, StateHeld} {
		id := string(rune('a' + i))
		if err := s.Write(Job{ID: id, Kind: "dag", State: state, CreatedAt: time.Now().UTC().Add(time.Duration(i) * time.Second), Body: childBody(t, id, "x", 4)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.MarkInterrupted(); err != nil { // opens the set
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, _, logs := activeSetStore(t, files)
	held, err := s2.CountActive("dag", StateHeld)
	if err != nil || held != 2 {
		t.Fatalf("held dag runs = %d, %v", held, err)
	}
	unfinished, err := s2.ListUnfinished("dag")
	if err != nil || len(unfinished) != 4 {
		t.Fatalf("unfinished = %d, %v (want running, 2 held, interrupted)", len(unfinished), err)
	}
	for _, job := range unfinished {
		if len(job.Body) == 0 {
			t.Fatalf("%s listed without its body", job.ID)
		}
	}
	if n := logs.count("jobs index built"); n != 0 {
		t.Fatalf("%d index builds for an unfinished listing and a held count", n)
	}
	all, err := s2.List("dag") // builds the index
	if err != nil || len(all) != 6 {
		t.Fatalf("List = %d, %v", len(all), err)
	}
	again, err := s2.ListUnfinished("dag")
	if err != nil || len(again) != len(unfinished) {
		t.Fatalf("after the index: %d unfinished, before %d (%v)", len(again), len(unfinished), err)
	}
	for i := range again {
		if again[i].ID != unfinished[i].ID || again[i].State != unfinished[i].State || string(again[i].Body) != string(unfinished[i].Body) {
			t.Fatalf("unfinished job %d differs between the set path and the index path: %+v vs %+v", i, again[i], unfinished[i])
		}
	}
}
