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

	"github.com/jeffpierce/gormlin/internal/goals"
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
	t         *testing.T
	root      string
	homes     *homes.Homes
	jobs      *jobfiles.Store
	cmd       *jobs.Store
	life      *failingLifecycle
	children  *fakeChildren
	ts        *fakeTranscripts
	settings  *fakeSettings
	committed *committed
	logs      *safeBuf
	now       time.Time
	sw        *Sweeper
	child     *flakyOwner
	prepared  int // how many times the sweep read the delete context (goals.BuildCommandChildren)
}

var kinds = []string{"command", "child", "dag", "goal", "dag_command"}

// newEnv composes the real homes, the real jobfiles store, the real joblifecycle service and the real command
// job store (for ResultOwed) on a temp data root, with the production guard and fence of command jobs
// registered. Only the child delivery review, the transcripts and the settings are fakes; the guards of the other
// kinds are permissive here because their owners are tested in their own packages. The clock is a field the test
// moves forward, and the jobs store's archive stamp reads it.
func newEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	svc := joblifecycle.New(h.Jobs, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	child := &flakyOwner{}
	for _, kind := range kinds {
		var owner joblifecycle.Syncer = joblifecycle.Uncached{}
		if kind == "child" {
			owner = child // the child owner can be told to fail its drop of an archived job
		}
		if err := svc.Register(kind, owner); err != nil {
			t.Fatal(err)
		}
		if kind == "command" {
			continue
		}
		if err := svc.RegisterDeleteGuard(kind, func(context.Context, jobfiles.Job) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.RegisterDeleteGuard("command", func(ctx context.Context, job jobfiles.Job) error {
		return goals.VerifyCommandJobDisposition(ctx, h.Jobs, job)
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetDeleteFence("command", func(ctx context.Context, job jobfiles.Job) (func(), error) {
		return nil, jobs.VerifyDeleteResult(ctx, job, nil) // the production fallback fence: no result to preserve passes, a transferred one is refused
	}); err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, root: root, homes: h, child: child, jobs: h.Jobs, cmd: jobs.NewStore(h, nil), life: &failingLifecycle{Service: svc, fail: map[string]error{}},
		children: &fakeChildren{owed: map[string]string{}}, ts: &fakeTranscripts{results: map[seam.OpaqueID]error{}, deleteErr: map[seam.OpaqueID]error{}},
		settings: &fakeSettings{}, committed: &committed{}, logs: &safeBuf{}, now: time.Now()}
	e.jobs.UseClock(func() time.Time { return e.now })
	if err := e.cmd.InstallResultObserver(e.committed.check); err != nil {
		t.Fatal(err)
	}
	e.settings.set(seam.StorageSettings{ArchiveCommandJobsAfterHours: 24, ArchiveWorkJobsAfterDays: 7, ArchiveTranscriptsAfterDays: 7, DeleteArchivedCommandJobsAfterDays: 30})
	e.build()
	return e
}

func (e *env) build() {
	sw, err := New(Config{Context: context.Background(), Jobs: e.jobs, Files: e.homes.Files, Lifecycle: e.life, Owed: e.cmd, Children: e.children, Transcripts: e.ts, Settings: e.settings,
		PrepareDelete: func(ctx context.Context) (context.Context, error) {
			e.prepared++
			children, err := goals.BuildCommandChildren(ctx, e.jobs)
			return goals.WithCommandChildren(ctx, children), err
		},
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
	if doc, ok := body.(map[string]any); ok && kind == "dag" {
		doc["run_id"] = id // a run's body names the run it belongs to
	}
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

func (e *env) hot(id string) bool { return exists(filepath.Join(e.root, "jobs", id+".json")) }
func (e *env) archived(id string) bool {
	return exists(filepath.Join(e.root, "jobs", "archive", id+".json"))
}
func (e *env) stamped(id string) bool {
	return exists(filepath.Join(e.root, "jobs", "archive", id+jobfiles.ArchiveStampExt))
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
