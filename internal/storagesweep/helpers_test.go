package storagesweep

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// safeBuf is a log sink the scheduled pass writes while the test reads it.
type safeBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *safeBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }
func (s *safeBuf) Reset()                      { s.mu.Lock(); s.b.Reset(); s.mu.Unlock() }

type fakeSettings struct {
	mu sync.Mutex
	s  seam.StorageSettings
	// gate, when set, holds ReadStorageSettings until it is closed, so a test can keep a pass running.
	gate    chan struct{}
	entered chan struct{}
}

func (f *fakeSettings) set(s seam.StorageSettings) { f.mu.Lock(); f.s = s; f.mu.Unlock() }
func (f *fakeSettings) ReadStorageSettings(context.Context) (seam.StorageSettings, error) {
	if f.entered != nil {
		select {
		case f.entered <- struct{}{}:
		default:
		}
	}
	if f.gate != nil {
		<-f.gate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.s, nil
}

type fakeResults struct{ queued []string }

func (f *fakeResults) QueuedJobResults(context.Context, int) ([]seam.JobResultOutboxRecord, error) {
	var out []seam.JobResultOutboxRecord
	for _, id := range f.queued {
		out = append(out, seam.JobResultOutboxRecord{Result: seam.JobTerminalResult{Source: seam.JobTarget{JobID: seam.OpaqueID(id)}}})
	}
	return out, nil
}

// failingLifecycle refuses the ids in fail, as a real lifecycle refuses a job it cannot move.
type failingLifecycle struct {
	*joblifecycle.Service
	mu   sync.Mutex
	fail map[string]error
	log  []string
}

func (f *failingLifecycle) Archive(id, by string) error {
	f.mu.Lock()
	err := f.fail[id]
	f.log = append(f.log, "archive "+id)
	f.mu.Unlock()
	if err != nil {
		return err
	}
	return f.Service.Archive(id, by)
}

func (f *failingLifecycle) Delete(id, by string) error {
	f.mu.Lock()
	err := f.fail["delete "+id]
	f.log = append(f.log, "delete "+id)
	f.mu.Unlock()
	if err != nil {
		return err
	}
	return f.Service.Delete(id, by)
}

// fakeChildren answers the delivery review: the words for an id in owed, empty for the rest.
type fakeChildren struct{ owed map[string]string }

func (f *fakeChildren) ArchivedJobDeliveryReview(_ context.Context, job jobfiles.Job) (string, error) {
	return f.owed[job.ID], nil
}

type fakeTranscripts struct {
	candidates []conversation.ArchiveCandidate
	results    map[seam.OpaqueID]error
	archived   []seam.OpaqueID
	idleBefore time.Time
}

func (f *fakeTranscripts) ArchiveCandidates(_ context.Context, idleBefore time.Time) ([]conversation.ArchiveCandidate, error) {
	f.idleBefore = idleBefore
	return f.candidates, nil
}

func (f *fakeTranscripts) ArchiveForStorageSweep(_ context.Context, id seam.OpaqueID) (conversation.StorageArchiveResult, error) {
	if err := f.results[id]; err != nil {
		return conversation.StorageArchiveResult{}, err
	}
	f.archived = append(f.archived, id)
	return conversation.StorageArchiveResult{OriginalBytes: 1000, CompressedBytes: 100}, nil
}

type env struct {
	t        *testing.T
	root     string
	files    *filestore.Store
	jobs     *jobfiles.Store
	life     *failingLifecycle
	results  *fakeResults
	children *fakeChildren
	ts       *fakeTranscripts
	settings *fakeSettings
	logs     *safeBuf
	now      time.Time
	sw       *Sweeper
}

var kinds = []string{"command", "child", "dag", "goal", "dag_command"}

// newEnv composes the real jobfiles store and the real joblifecycle service on a temp data root; only the
// result queue, the transcripts and the settings are fakes. The clock is a field the test moves forward.
func newEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	files, err := filestore.New(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	svc := joblifecycle.New(jobs, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	for _, kind := range kinds {
		if err := svc.Register(kind, joblifecycle.Uncached{}); err != nil {
			t.Fatal(err)
		}
		if err := svc.RegisterDeleteGuard(kind, func(context.Context, jobfiles.Job) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	e := &env{t: t, root: root, files: files, jobs: jobs, life: &failingLifecycle{Service: svc, fail: map[string]error{}}, results: &fakeResults{}, children: &fakeChildren{owed: map[string]string{}},
		ts: &fakeTranscripts{results: map[seam.OpaqueID]error{}}, settings: &fakeSettings{}, logs: &safeBuf{}, now: time.Now()}
	e.settings.set(seam.StorageSettings{ArchiveCommandJobsAfterHours: 24, ArchiveWorkJobsAfterDays: 7, ArchiveTranscriptsAfterDays: 7, DeleteArchivedCommandJobsAfterDays: 30})
	e.build()
	return e
}

func (e *env) build() {
	sw, err := New(Config{Context: context.Background(), Jobs: e.jobs, Files: e.files, Lifecycle: e.life, Results: e.results, Children: e.children, Transcripts: e.ts, Settings: e.settings,
		Log: slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug})), Now: func() time.Time { return e.now }})
	if err != nil {
		e.t.Fatal(err)
	}
	e.sw = sw
}

// advance moves the clock; the jobs were written "now", so they age by exactly this much.
func (e *env) advance(d time.Duration) { e.now = e.now.Add(d) }

func (e *env) sweep() seam.StorageSweepReply {
	e.t.Helper()
	reply, err := e.sw.SweepNow(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	return reply
}

func (e *env) write(id, kind, state string, body any) {
	e.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.jobs.Write(jobfiles.Job{ID: id, Kind: kind, State: state, Body: raw}); err != nil {
		e.t.Fatal(err)
	}
}

// writeRaw puts an envelope on disk the way a previous process left it, for kinds the store only writes through their owner.
func (e *env) writeRaw(id, kind, state string) {
	e.t.Helper()
	raw, _ := json.Marshal(jobfiles.Job{ID: id, Kind: kind, State: state, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err := os.WriteFile(filepath.Join(e.root, "jobs", id+".json"), raw, 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) commandBody(id string, waiter *seam.JobWaiter, delivery *seam.JobResultOutboxRecord) map[string]any {
	body := map[string]any{"record": seam.JobRecord{JobTarget: seam.JobTarget{JobID: seam.OpaqueID(id), JobAttemptID: "attempt"}}}
	if waiter != nil {
		body["waiter"] = waiter
	}
	if delivery != nil {
		body["result_delivery"] = delivery
	}
	return body
}

func (e *env) hot(id string) bool { return exists(filepath.Join(e.root, "jobs", id+".json")) }
func (e *env) archived(id string) bool {
	return exists(filepath.Join(e.root, "jobs", "archive", id+".json"))
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func kindRow(t *testing.T, r seam.StorageSweepReply, kind string) seam.StorageSweepKind {
	t.Helper()
	for _, k := range r.Kinds {
		if k.Kind == kind {
			return k
		}
	}
	return seam.StorageSweepKind{Kind: kind}
}

func skipped(row seam.StorageSweepKind, reason string) int {
	for _, s := range row.Skipped {
		if s.Reason == reason {
			return s.Count
		}
	}
	return 0
}

var errBoom = errors.New("disk said no")
