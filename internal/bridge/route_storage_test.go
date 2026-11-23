package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type fakeStorageSettings struct {
	mu       sync.Mutex
	current  seam.StorageSettings
	problems []seam.StorageFieldProblem
}

func (f *fakeStorageSettings) ReadStorageSettings(context.Context) (seam.StorageSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.current, nil
}

func (f *fakeStorageSettings) DefaultStorageSettings() seam.StorageSettings {
	return seam.StorageSettings{ArchiveCommandJobsAfterHours: 24, ArchiveWorkJobsAfterDays: 7, ArchiveTranscriptsAfterDays: 7, DeleteArchivedCommandJobsAfterDays: 30}
}

func (f *fakeStorageSettings) SaveStorageSettings(_ context.Context, s seam.StorageSettings) (seam.StorageSettings, []string, []seam.StorageFieldProblem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.problems) > 0 {
		return f.current, nil, f.problems, nil
	}
	changed := []string{}
	if s.ArchiveCommandJobsAfterHours != f.current.ArchiveCommandJobsAfterHours {
		changed = append(changed, "archive_command_jobs_after_hours")
	}
	f.current = s
	return s, changed, nil, nil
}

type fakeSweeper struct{ calls int }

func (f *fakeSweeper) SweepNow(context.Context) (seam.StorageSweepReply, error) {
	f.calls++
	return seam.StorageSweepReply{Archived: 3, BytesBefore: 900, BytesAfter: 100, Message: "Archived 3.",
		Kinds: []seam.StorageSweepKind{{Kind: seam.StorageKindCommand, Archived: 3, Skipped: []seam.StorageSkipReason{{Reason: seam.StorageSkipRunning, Count: 1}}}}}, nil
}

func (f *fakeSweeper) Sizes(context.Context) (seam.StorageSizesReply, error) {
	return seam.StorageSizesReply{JobEnvelopes: seam.StorageAreaSize{Bytes: 10, Files: 2}}, nil
}

func sendStorage(t *testing.T, deps Deps, kind Kind, request any) (postedMessage, string) {
	t.Helper()
	var logs bytes.Buffer
	deps.Log = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	page := &fakePageChannel{}
	Attach(page, deps)
	body, err := json.Marshal(map[string]any{"schema_version": SchemaStorage, "correlation_id": "corr-storage", "payload": request})
	if err != nil {
		t.Fatal(err)
	}
	page.invoke(string(kind), body)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if posts := page.snapshot(); len(posts) > 0 {
			return posts[0], logs.String()
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no reply posted for the storage request")
	return postedMessage{}, ""
}

func storageReplyOf(t *testing.T, post postedMessage) seam.StorageReply {
	t.Helper()
	outer, ok := post.payload.(outboundPayload)
	if !ok {
		t.Fatalf("expected a reply, got payload type %T (%+v)", post.payload, post.payload)
	}
	reply, ok := outer.Inner.(seam.StorageReply)
	if !ok {
		t.Fatalf("unexpected inner type %T", outer.Inner)
	}
	return reply
}

func storageDeps(settings *fakeStorageSettings, sweeper seam.StorageSweeper) Deps {
	return Deps{Endpoint: &seam.SurfaceEndpoint{EndpointID: "e", PrincipalID: "p", HostID: "h"}, Lanes: NewLanes(nil), Storage: settings, StorageSweeper: sweeper}
}

// Without a sweeper the settings still read and save, and sizes and Run now answer plainly that cleanup is not running, logged at INFO.
func TestStorageRouteWithoutSweeperSaysSoPlainly(t *testing.T) {
	settings := &fakeStorageSettings{current: seam.StorageSettings{ArchiveCommandJobsAfterHours: 24}}
	post, _ := sendStorage(t, storageDeps(settings, nil), KindQuery, seam.StorageRequest{Action: seam.StorageActionRead})
	if r := storageReplyOf(t, post); r.SweeperRunning || r.Settings.ArchiveCommandJobsAfterHours != 24 || r.Defaults.DeleteArchivedCommandJobsAfterDays != 30 {
		t.Fatalf("read = %+v", r)
	}
	post, _ = sendStorage(t, storageDeps(settings, nil), KindCommand, seam.StorageRequest{Action: seam.StorageActionSave, Settings: &seam.StorageSettings{ArchiveCommandJobsAfterHours: 48}})
	if r := storageReplyOf(t, post); !r.Saved || len(r.Changed) != 1 || r.Settings.ArchiveCommandJobsAfterHours != 48 || len(r.Problems) != 0 {
		t.Fatalf("save without a sweeper = %+v", r)
	}
	post, logs := sendStorage(t, storageDeps(settings, nil), KindCommand, seam.StorageRequest{Action: seam.StorageActionSweep})
	r := storageReplyOf(t, post)
	if r.SweeperRunning || r.Sweep != nil || r.Message != "Storage cleanup is not running in this build yet." {
		t.Fatalf("sweep without a sweeper = %+v", r)
	}
	if !strings.Contains(logs, `"msg":"bridge: storage sweep not run"`) || !strings.Contains(logs, `"level":"INFO"`) || !strings.Contains(logs, "no storage sweeper is composed") {
		t.Fatalf("no INFO decision line:\n%s", logs)
	}
	post, _ = sendStorage(t, storageDeps(settings, nil), KindQuery, seam.StorageRequest{Action: seam.StorageActionSizes})
	if r := storageReplyOf(t, post); r.Sizes != nil || r.Message != "Storage cleanup is not running in this build yet." {
		t.Fatalf("sizes without a sweeper = %+v", r)
	}
}

// With a sweeper, Run now returns its reply and logs arrival and answer; sizes are passed through.
func TestStorageRouteWithSweeperRunsAndReports(t *testing.T) {
	settings, sweeper := &fakeStorageSettings{}, &fakeSweeper{}
	post, logs := sendStorage(t, storageDeps(settings, sweeper), KindCommand, seam.StorageRequest{Action: seam.StorageActionSweep})
	r := storageReplyOf(t, post)
	if !r.SweeperRunning || r.Sweep == nil || r.Sweep.Archived != 3 || r.Message != "Archived 3." || sweeper.calls != 1 {
		t.Fatalf("sweep = %+v (calls %d)", r, sweeper.calls)
	}
	for _, want := range []string{`"msg":"bridge: storage sweep requested"`, `"sweeper_installed":true`, `"msg":"bridge: storage sweep answered"`, `"archived":3`} {
		if !strings.Contains(logs, want) {
			t.Fatalf("log lacks %s:\n%s", want, logs)
		}
	}
	post, _ = sendStorage(t, storageDeps(settings, sweeper), KindQuery, seam.StorageRequest{Action: seam.StorageActionSizes})
	if r := storageReplyOf(t, post); r.Sizes == nil || r.Sizes.JobEnvelopes.Files != 2 {
		t.Fatalf("sizes = %+v", r)
	}
}

// A refused value comes back as a problem at its field and stores nothing; a malformed or mismatched request is refused.
func TestStorageRouteRefusals(t *testing.T) {
	settings := &fakeStorageSettings{current: seam.StorageSettings{ArchiveCommandJobsAfterHours: 24},
		problems: []seam.StorageFieldProblem{{Field: "archive_work_jobs_after_days", Message: "Archive child, DAG and goal jobs after: enter a whole number of days from 1 to 3650, or 0 for never."}}}
	post, logs := sendStorage(t, storageDeps(settings, nil), KindCommand, seam.StorageRequest{Action: seam.StorageActionSave, Settings: &seam.StorageSettings{ArchiveWorkJobsAfterDays: -1}})
	r := storageReplyOf(t, post)
	if r.Saved || len(r.Problems) != 1 || r.Problems[0].Field != "archive_work_jobs_after_days" || r.Settings.ArchiveCommandJobsAfterHours != 24 || !strings.Contains(logs, `"msg":"bridge: storage settings refused"`) {
		t.Fatalf("refused save = %+v\n%s", r, logs)
	}
	for name, request := range map[string]struct {
		kind Kind
		body any
	}{
		"save with no settings": {KindCommand, seam.StorageRequest{Action: seam.StorageActionSave}},
		"sweep as a query":      {KindQuery, seam.StorageRequest{Action: seam.StorageActionSweep}},
		"unknown action":        {KindCommand, map[string]any{"action": "wipe"}},
		"unknown field":         {KindQuery, map[string]any{"action": "read", "expected_revision": 3}},
	} {
		post, _ := sendStorage(t, storageDeps(settings, nil), request.kind, request.body)
		if _, ok := post.payload.(errorPayload); !ok {
			t.Errorf("%s: expected a bridge error, got %T", name, post.payload)
		}
	}
}
