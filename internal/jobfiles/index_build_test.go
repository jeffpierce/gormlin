package jobfiles

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// indexFixture writes n envelopes straight into their kind folders (a few with multi-MB
// bodies, one unreadable file, a few archived) and returns an unbuilt Store
// whose log lines are captured.
func indexFixture(t *testing.T, n int) (*Store, *filestore.Store, *syncBuffer) {
	t.Helper()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, folder := range []string{KindFolder("command"), KindFolder("dag"), KindFolder("goal"), KindFolder("child"), KindArchiveFolder("command"), KindArchiveFolder("dag"), KindArchiveFolder("goal"), KindArchiveFolder("child")} {
		dir, _ := files.Path(folder)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// Creating thousands of files is slow on Windows; write them in parallel.
	var wg sync.WaitGroup
	failed := make(chan error, n)
	gate := make(chan struct{}, 16)
	for i := 0; i < n; i++ {
		pad := "x"
		if i%700 == 0 {
			pad = strings.Repeat("padding-", 400_000) // ~3 MB
		}
		kind := []string{"command", "dag", "goal", "child"}[i%4]
		state := []string{StateDone, StateRunning, StateFailed}[i%3]
		body, _ := json.Marshal(map[string]any{"n": i, "pad": pad})
		job := Job{ID: fmt.Sprintf("job-%05d", i), Kind: kind, State: state, Title: fmt.Sprint("t", i),
			CreatedAt: base.Add(time.Duration(i) * time.Second), UpdatedAt: base, Body: body}
		folder := KindFolder(kind)
		if i%250 == 249 {
			job.State, folder = StateDone, KindArchiveFolder(kind)
		}
		raw, err := json.Marshal(job)
		if err != nil {
			t.Fatal(err)
		}
		path, _ := files.Path(folder + "/" + job.ID + ".json")
		wg.Add(1)
		gate <- struct{}{}
		go func() {
			defer func() { <-gate; wg.Done() }()
			if err := os.WriteFile(path, raw, 0o600); err != nil { // no fsync: the fixture is thousands of files
				failed <- err
			}
		}()
	}
	wg.Wait()
	close(failed)
	if err := <-failed; err != nil {
		t.Fatal(err)
	}
	bad, _ := files.Path(KindFolder("command") + "/broken.json")
	if err := os.WriteFile(bad, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	return New(files, slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))), files, logs
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// logLine returns the first decoded JSON log record whose msg is msg.
func (b *syncBuffer) logLine(t *testing.T, msg string) map[string]any {
	t.Helper()
	for _, line := range strings.Split(b.String(), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) == nil && rec["msg"] == msg {
			return rec
		}
	}
	return nil
}

func TestParallelIndexEqualsTheSerialFolderRead(t *testing.T) {
	store, _, logs := indexFixture(t, 3000)
	store.mu.Lock()
	want, failures, err := store.readActiveFoldersLocked() // the old serial build
	store.mu.Unlock()
	if err != nil || len(failures) != 1 {
		t.Fatalf("serial read: failures=%v err=%v", failures, err)
	}
	got, err := store.List("")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parallel index differs from the serial read: %d vs %d jobs", len(got), len(want))
	}
	envelopes, err := store.ListEnvelopes("")
	if err != nil || len(envelopes) != len(want) {
		t.Fatalf("envelopes: %d jobs, err %v", len(envelopes), err)
	}
	for i, env := range envelopes {
		expected := want[i]
		expected.Body = nil
		if !reflect.DeepEqual(env, expected) {
			t.Fatalf("envelope %d = %+v, want %+v", i, env, expected)
		}
	}
	kinds, err := store.ListEnvelopes("dag")
	if err != nil || len(kinds) == 0 || kinds[0].Kind != "dag" {
		t.Fatalf("kind filter: %v %v", kinds, err)
	}
	// Mutating a listed body must not reach the index.
	got[0].Body[0] = 'X'
	again, _ := store.List("")
	if again[0].Body[0] == 'X' {
		t.Fatal("List handed out the index's own body bytes")
	}
	line := logs.logLine(t, "jobs index built")
	if line == nil {
		t.Fatalf("no 'jobs index built' line in %s", logs.String())
	}
	for _, key := range []string{"files", "bytes", "workers", "elapsed_ms", "lock_held_ms", "unreadable"} {
		if _, ok := line[key]; !ok {
			t.Fatalf("'jobs index built' lacks %q: %v", key, line)
		}
	}
	// One build per kind: their totals are the whole active home.
	unreadable, files, bytes := 0.0, 0.0, 0.0
	for _, raw := range strings.Split(logs.String(), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(raw), &rec) == nil && rec["msg"] == "jobs index built" {
			unreadable, files, bytes = unreadable+rec["unreadable"].(float64), files+rec["files"].(float64), bytes+rec["bytes"].(float64)
		}
	}
	if unreadable != 1 || files < 2900 || bytes < 8e6 {
		t.Fatalf("'jobs index built' totals: unreadable %v files %v bytes %v", unreadable, files, bytes)
	}
	if logs.logLine(t, "job file unreadable") == nil {
		t.Fatal("the unreadable file was not logged")
	}
}

// holdBuild makes the next build wait after listing the folder, until release.
func holdBuild(store *Store) (entered <-chan struct{}, release func()) {
	in, gate := make(chan struct{}), make(chan struct{})
	var once sync.Once
	store.indexReadHook = func() {
		once.Do(func() { close(in); <-gate })
	}
	return in, func() { close(gate) }
}

func TestReadWriteArchiveDeleteDoNotWaitForTheBuildAndLandInTheIndex(t *testing.T) {
	store, _, logs := indexFixture(t, 1200)
	entered, release := holdBuild(store)
	type listed struct {
		jobs []Job
		err  error
	}
	first := make(chan listed, 1)
	go func() { jobs, err := store.List(""); first <- listed{jobs, err} }()
	<-entered

	done := make(chan error, 1)
	started := time.Now()
	go func() {
		job, err := store.Read("job-00001")
		if err != nil || job.Title != "t1" {
			done <- fmt.Errorf("read during build = %+v, %v", job.ID, err)
			return
		}
		for _, w := range []Job{
			{ID: "created-during", Kind: "synthetic", State: StateDone, Title: "new"},
			{ID: "job-00002", Kind: "goal", State: StateDone, Title: "rewritten", Body: json.RawMessage(`{"n":2}`)},
		} {
			if err := store.Write(w); err != nil {
				done <- err
				return
			}
		}
		if err := store.Delete("job-00003", "test"); err != nil { // state done
			done <- err
			return
		}
		done <- store.Archive("job-00006") // state done
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Read/Write/Delete/Archive waited for the index build")
	}
	t.Logf("Read, 2 Writes, Delete and Archive completed in %s while the build was held", time.Since(started))
	select {
	case <-first:
		t.Fatal("the build finished although it was held; the test proves nothing")
	default:
	}
	release()
	res := <-first
	if res.err != nil {
		t.Fatal(res.err)
	}
	byID := map[string]Job{}
	for _, job := range res.jobs {
		byID[job.ID] = job
	}
	if byID["created-during"].Title != "new" {
		t.Fatal("a job created during the build is missing after the swap")
	}
	if byID["job-00002"].Title != "rewritten" {
		t.Fatalf("a write during the build was lost: %q", byID["job-00002"].Title)
	}
	if _, ok := byID["job-00003"]; ok {
		t.Fatal("a job deleted during the build is in the index")
	}
	if _, ok := byID["job-00006"]; ok {
		t.Fatal("a job archived during the build is in the index")
	}
	if len(byID) != len(res.jobs) {
		t.Fatal("duplicate ids in the listing")
	}
	// The held build is the first kind's (child): only the child deleted during it is overlaid; the other kinds' writes
	// landed before their own builds read their folders.
	line := logs.logLine(t, "jobs index built")
	if line == nil || line["kind"] != "child" || line["overlaid"].(float64) != 1 {
		t.Fatalf("'jobs index built' = %v", line)
	}
}

func TestFailedWriteDuringTheBuildDiscardsItAndTheNextListingIsRight(t *testing.T) {
	store, files, logs := indexFixture(t, 300)
	entered, release := holdBuild(store)
	first := make(chan []Job, 1)
	go func() { jobs, _ := store.List(""); first <- jobs }()
	<-entered
	if err := files.WriteJSON(KindFolder("dag")+"/job-00001.json", Job{ID: "job-00001", Kind: "dag", State: StateDone, Title: "outside"}); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	store.dropIndexLocked("test: write outcome unknown")
	store.mu.Unlock()
	release()
	jobs := <-first
	for _, job := range jobs {
		if job.ID == "job-00001" && job.Title != "outside" {
			t.Fatalf("a discarded build was served: %q", job.Title)
		}
	}
	if logs.logLine(t, "jobs index build discarded") == nil {
		t.Fatalf("discard not logged: %s", logs.String())
	}
	if line := logs.logLine(t, "jobs index built"); line == nil || line["rebuild_cause"] != "test: write outcome unknown" {
		t.Fatalf("the rebuild did not log its cause: %v", line)
	}
}
