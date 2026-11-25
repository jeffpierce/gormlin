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

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/jobs"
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

type env struct {
	t        *testing.T
	root     string
	homes    *homes.Homes
	jobs     *jobfiles.Store
	life     *failingLifecycle
	settings *fakeSettings
	logs     *safeBuf
	now      time.Time
	sw       *Sweeper
	flaky    *flakyOwner // the goal kind's owner, which a test can make fail its drop
	work     Work        // optional: child, DAG and goal jobs are swept only when it is set
	tr       Transcripts // optional
}

var kinds = []string{"command", "child", "dag", "goal", "dag_command"}

// newEnv uses a temporary jobs home, the real command job owner with its unattended delete check, and a goal owner\n// whose projection drop can fail.
func newEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	svc := joblifecycle.New(h.Jobs, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	flaky := &flakyOwner{} // the goal owner can be told to fail its drop of an archived job
	commands := jobs.NewStore(h, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	for _, kind := range kinds {
		var owner joblifecycle.Syncer = joblifecycle.Uncached{}
		guard := func(context.Context, jobfiles.Job) error { return nil }
		switch kind {
		case "command":
			owner, guard = commands, commands.VerifyUnattendedDelete
		case "goal":
			owner = flaky
		}
		if err := svc.Register(kind, owner); err != nil {
			t.Fatal(err)
		}
		if err := svc.RegisterDeleteGuard(kind, guard); err != nil {
			t.Fatal(err)
		}
	}
	e := &env{t: t, root: root, homes: h, flaky: flaky, jobs: h.Jobs, life: &failingLifecycle{Service: svc, fail: map[string]error{}},
		settings: &fakeSettings{}, logs: &safeBuf{}, now: time.Now()}
	e.jobs.UseClock(func() time.Time { return e.now })
	e.settings.set(seam.StorageSettings{DeleteCommandJobsAfterHours: 24, ArchiveWorkJobsAfterDays: 7, ArchiveTranscriptsAfterDays: 7})
	e.build()
	return e
}

func (e *env) build() {
	sw, err := New(Config{Context: context.Background(), Jobs: e.jobs, Files: e.homes.Files, Lifecycle: e.life, Settings: e.settings, Work: e.work, Transcripts: e.tr,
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
	if err := os.MkdirAll(filepath.Join(e.root, "jobs", kind), 0o700); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.root, "jobs", kind, id+".json"), raw, 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) commandBody(id string, waiter *seam.JobWaiter, delivery *seam.JobResultOutboxRecord) map[string]any {
	body := map[string]any{"record": seam.JobRecord{JobTarget: seam.JobTarget{JobID: seam.OpaqueID(id), JobAttemptID: "attempt"}, ReceiptID: "receipt", State: seam.JobTerminal}}
	if waiter != nil {
		w := *waiter
		w.JobTarget, w.WaiterID = seam.JobTarget{JobID: seam.OpaqueID(id), JobAttemptID: "attempt"}, "waiter"
		w.Parent = seam.JobParent{Conversation: seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "agent"}}
		body["waiter"] = w
	}
	if delivery != nil {
		body["result_delivery"] = delivery
	}
	return body
}

// hot and archived look for the job in every kind folder (jobs/<kind>/, jobs/archive/<kind>/ and its month folders).
func (e *env) hot(id string) bool {
	matches, _ := filepath.Glob(filepath.Join(e.root, "jobs", "*", id+".json"))
	for _, m := range matches {
		if filepath.Base(filepath.Dir(m)) != "archive" {
			return true
		}
	}
	return false
}
func (e *env) archived(id string) bool {
	flat, _ := filepath.Glob(filepath.Join(e.root, "jobs", "archive", "*", id+".json"))
	months, _ := filepath.Glob(filepath.Join(e.root, "jobs", "archive", "*", "*", id+".json"))
	return len(flat)+len(months) > 0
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
