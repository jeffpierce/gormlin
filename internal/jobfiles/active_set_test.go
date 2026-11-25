package jobfiles

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

func activeSetStore(t *testing.T, files *filestore.Store) (*Store, *filestore.Store, *syncBuffer) {
	t.Helper()
	if files == nil {
		var err error
		if files, err = filestore.New(t.TempDir(), nil); err != nil {
			t.Fatal(err)
		}
	}
	logs := &syncBuffer{}
	s := New(files, slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { _ = s.Close() })
	return s, files, logs
}

func (b *syncBuffer) count(msg string) int {
	return strings.Count(b.String(), `"msg":"`+msg+`"`)
}

// diskUnfinished is the truth: every envelope in jobs/ read from disk, the
// unfinished ones.
func diskUnfinished(t *testing.T, s *Store) map[string]Job {
	t.Helper()
	built, err := s.readActiveFolder()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]Job{}
	for id, job := range built.index {
		if !isTerminalState(job.State) {
			job.Body = nil
			out[id] = job
		}
	}
	return out
}

// diskKept is the set's whole content: the unfinished envelopes plus the finished
// ones of a tracked kind.
func diskKept(t *testing.T, s *Store) map[string]Job {
	t.Helper()
	built, err := s.readActiveFolder()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]Job{}
	for id, job := range built.index {
		if keptInSet(job) {
			job.Body = nil
			out[id] = job
		}
	}
	return out
}

func mapOf(jobs []Job) map[string]Job {
	out := make(map[string]Job, len(jobs))
	for _, job := range jobs {
		out[job.ID] = job
	}
	return out
}

func sameSet(t *testing.T, label string, got, want map[string]Job) {
	t.Helper()
	if missing, extra, changed := diffEnvelopes(got, want); missing+extra+changed != 0 {
		t.Fatalf("%s: %d jobs, want %d (missing %d, extra %d, changed %d)", label, len(got), len(want), missing, extra, changed)
	}
}

// assertAllViews checks the in-memory set, the saved file and the disk agree.
func assertAllViews(t *testing.T, label string, s *Store) {
	t.Helper()
	if err := s.FlushActiveSet(5 * time.Second); err != nil {
		t.Fatalf("%s: flush: %v", label, err)
	}
	want := diskUnfinished(t, s)
	listed, err := s.ListActiveEnvelopes("")
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	for _, job := range listed {
		if job.Body != nil {
			t.Fatalf("%s: %s listed with a body", label, job.ID)
		}
	}
	sameSet(t, label+": ListActiveEnvelopes vs disk", mapOf(listed), want)
	saved, _, cause := s.loadActiveSetFile()
	if cause != "" {
		t.Fatalf("%s: saved file not trusted after a flush: %s", label, cause)
	}
	sameSet(t, label+": saved file vs disk", saved, diskKept(t, s))
	for _, kind := range []string{"child", "setup"} {
		byKind, _ := s.ListActiveEnvelopes(kind)
		for _, job := range byKind {
			if job.Kind != kind {
				t.Fatalf("%s: kind filter %s returned %s", label, kind, job.Kind)
			}
		}
	}
}

func TestActiveSetEqualsFullBuildAcrossEveryKindOfChange(t *testing.T) {
	s, files, logs := activeSetStore(t, nil)
	kinds := []string{"command", "dag", "goal", "child", "setup"}
	states := []string{StateRunning, StateHeld, StateDone, StateFailed, StateCancelled, StateInterrupted}

	// First use: no file, so the set is derived from the full build and says why.
	if first, err := s.ListActiveEnvelopes(""); err != nil || len(first) != 0 {
		t.Fatalf("empty store: %v %v", first, err)
	}
	if line := logs.logLine(t, "jobs active set loaded"); line == nil || line["source"] != "rebuilt" || line["cause"] != "no active set file" {
		t.Fatalf("first load = %v", line)
	}
	if line := logs.logLine(t, "jobs index built for every kind"); line == nil || line["trigger"] != "active_set_rebuild" {
		t.Fatalf("index build trigger = %v", line)
	}

	for i := 0; i < 48; i++ {
		id := fmt.Sprintf("j-%02d", i)
		job := Job{ID: id, Kind: kinds[i%len(kinds)], State: states[i%len(states)], Title: id,
			Owner: Owner{ConversationID: "conv-" + id}, Body: []byte(fmt.Sprintf(`{"n":%d}`, i))}
		if err := s.Write(job); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
	}
	assertAllViews(t, "after creates", s)

	// running -> done/failed, held -> interrupted, interrupted -> running.
	for i := 0; i < 48; i++ {
		id := fmt.Sprintf("j-%02d", i)
		job, err := s.Read(id)
		if err != nil {
			t.Fatal(err)
		}
		switch job.State {
		case StateRunning:
			job.State = StateDone
		case StateHeld:
			job.State = StateInterrupted
		case StateInterrupted:
			job.State = StateRunning
		default:
			continue
		}
		if err := s.Write(job); err != nil {
			t.Fatalf("rewrite %s: %v", id, err)
		}
	}
	assertAllViews(t, "after state changes", s)

	// Delete finished jobs, archive one finished and one interrupted job, bring the interrupted one back.
	deleted := 0
	for i := 0; i < 48 && deleted < 4; i++ {
		id := fmt.Sprintf("j-%02d", i)
		if job, _ := s.Read(id); job.State == StateDone && job.Kind != "command" && job.Kind != "dag" {
			if err := s.Delete(id, "test"); err != nil {
				t.Fatalf("delete %s: %v", id, err)
			}
			deleted++
		}
	}
	var interrupted, finished string
	for i := 47; i >= 0 && (interrupted == "" || finished == ""); i-- {
		id := fmt.Sprintf("j-%02d", i)
		job, err := s.Read(id)
		if err != nil {
			continue
		}
		if job.State == StateInterrupted && interrupted == "" {
			interrupted = id
		}
		if job.State == StateFailed && finished == "" {
			finished = id
		}
	}
	for _, id := range []string{interrupted, finished} {
		if err := s.Archive(id); err != nil {
			t.Fatalf("archive %s: %v", id, err)
		}
	}
	assertAllViews(t, "after delete and archive", s)
	if err := s.Unarchive(interrupted); err != nil {
		t.Fatal(err)
	}
	assertAllViews(t, "after unarchive", s)

	// Replace-reconcile: an interrupted job becomes running through the exact replacement path.
	for i := 0; i < 48; i++ {
		id := fmt.Sprintf("j-%02d", i)
		current, err := s.Read(id)
		if err != nil || current.State != StateInterrupted {
			continue
		}
		next := current
		next.State, next.Title = StateRunning, "replaced"
		next = PrepareActiveReplacement(next)
		matched, attempted, notify, err := s.ReplaceActiveIfUnchangedDeferred(context.Background(), current, next)
		if err != nil || !matched {
			t.Fatalf("replace %s: matched=%v err=%v", id, matched, err)
		}
		notify()
		if confirmed, err := s.ConfirmActiveReplacement(context.Background(), attempted); err != nil || !confirmed {
			t.Fatalf("confirm %s: %v %v", id, confirmed, err)
		}
		break
	}
	assertAllViews(t, "after replace-reconcile", s)
	if n := logs.count("jobs index built for every kind"); n != 1 {
		t.Fatalf("the index was built %d times; only the first listing may build it", n)
	}

	// The next start loads the saved set and never reads the jobs folder.
	want := diskUnfinished(t, s)
	kept := len(diskKept(t, s))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, _, logs2 := activeSetStore(t, files)
	got, err := s2.ListActiveEnvelopes("")
	if err != nil {
		t.Fatal(err)
	}
	sameSet(t, "after restart", mapOf(got), want)
	line := logs2.logLine(t, "jobs active set loaded")
	if line == nil || line["source"] != "file" || line["jobs"].(float64) != float64(kept) || line["bytes"].(float64) <= 0 {
		t.Fatalf("restart load = %v", line)
	}
	for _, key := range []string{"elapsed_ms", "cause"} {
		if _, ok := line[key]; !ok {
			t.Fatalf("'jobs active set loaded' lacks %q: %v", key, line)
		}
	}
	if logs2.count("jobs index built") != 0 {
		t.Fatal("the restart read the whole jobs folder")
	}
}

func mustPath(t *testing.T, files *filestore.Store, rel string) string {
	t.Helper()
	p, err := files.Path(rel)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
