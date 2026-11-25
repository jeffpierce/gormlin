package jobcontrol

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type corruptActionOnSave struct {
	once sync.Once
	path string
	err  error
}

func (s *corruptActionOnSave) Changed(_ seam.StateTopic, _ string, _ int64) {
	s.once.Do(func() {
		f, err := os.OpenFile(s.path, os.O_APPEND|os.O_WRONLY, 0)
		if err == nil {
			_, err = f.WriteString("{")
			_ = f.Close()
		}
		s.err = err
	})
}

type observedStopProcess struct{ stopped chan struct{} }

func (*observedStopProcess) Identity() seam.HostProcessIdentity { return seam.HostProcessIdentity{} }
func (p *observedStopProcess) Terminate(context.Context) error  { close(p.stopped); return nil }
func (*observedStopProcess) Wait(context.Context) (seam.JobProcessExit, error) {
	return seam.JobProcessExit{}, nil
}
func (*observedStopProcess) Close() error { return nil }

func assertActionDamageRetained(t *testing.T, path string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(filepath.Dir(path), "damage"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".jsonl" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(filepath.Dir(path), "damage", entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if len(data) > 0 && data[len(data)-1] == '{' {
			return
		}
	}
	t.Fatal("injected tail was not retained")
}

func TestAnchoredCancelStillRequestsStopWhenJournalCommitFails(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	owner := seam.HostProcessIdentity{MachineID: "m", PID: 17, CreationToken: "host"}
	store := jobs.NewStore(h, log)
	admission, err := store.Admit(ctx, seam.JobStartIntent{Owner: owner, Producer: seam.JobProducer{OperationID: "op", ToolCallID: "tool"}})
	if err != nil {
		t.Fatal(err)
	}
	target := admission.Job.JobTarget
	path := filepath.Join(h.Files.Root(), "jobs", "command", string(target.JobID)+".actions", "history.jsonl")
	sink := &corruptActionOnSave{path: path}
	h.Jobs.SetStateChangeSink(sink)
	process := &observedStopProcess{stopped: make(chan struct{})}
	e := &execution{job: admission.Job, process: process, launchCancel: func() {}, ready: make(chan struct{}), done: make(chan struct{})}
	close(e.ready)
	a := &Authority{Options: Options{Store: store, Owner: owner, Logger: log}, live: map[seam.JobTarget]*execution{target: e}, closed: make(chan struct{})}
	command := seam.JobCancelCommand{JobTarget: target, CommandID: "cancel"}
	got, err := a.Cancel(ctx, command)
	if err != nil || got.Action.Receipt.CommandID != command.CommandID {
		t.Fatalf("saved admission %+v: %v", got, err)
	}
	if sink.err != nil {
		t.Fatalf("inject journal fault: %v", sink.err)
	}
	select {
	case <-process.stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("saved Stop did not reach process")
	}
	a.controls.Wait()
	page, err := store.ActionPage(ctx, target, "", 10)
	if err != nil || page.IncompleteReason != seam.JobReplayPriorTargetUnknown {
		t.Fatalf("damaged history was not qualified: %+v %v", page, err)
	}
	h.Jobs.SetStateChangeSink(nil)
	assertActionDamageRetained(t, path)
	if _, err = store.SetAction(ctx, target, command.CommandID, owner, seam.JobActionRequested, "termination_requested"); err != nil {
		t.Fatal(err)
	}
	reopened := jobs.NewStore(h, log)
	page, err = reopened.ActionPage(ctx, target, "", 10)
	if err != nil || page.IncompleteReason != seam.JobReplayPriorTargetUnknown || len(page.Actions) != 1 || page.Actions[0].State != seam.JobActionRequested || page.Actions[0].Receipt.ReceiptID != got.Action.Receipt.ReceiptID {
		t.Fatalf("reopened progress %+v: %v", page, err)
	}
}

func TestAnchoredDetachStillTransfersWhenJournalCommitFails(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	owner := seam.HostProcessIdentity{MachineID: "m", PID: 17, CreationToken: "host"}
	store := jobs.NewStore(h, log)
	parent := seam.JobParent{OperationID: "op", CommandID: "cmd", UsageAttemptID: "usage", Conversation: seam.ConversationCoordinate{ConversationID: "c", StandingAgentID: "a"}, Binding: seam.WorkBindingIntent{ModelBindingID: "binding"}, ConfigRevision: seam.ConfigRevisionString("1")}
	admission, err := store.AdmitForeground(ctx, seam.JobStartIntent{Owner: owner, Producer: seam.JobProducer{OperationID: "op", ToolCallID: "tool"}}, seam.JobForegroundIntent{Parent: parent, ExecutionDeadline: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	target := admission.Job.JobTarget
	path := filepath.Join(h.Files.Root(), "jobs", "command", string(target.JobID)+".actions", "history.jsonl")
	sink := &corruptActionOnSave{path: path}
	h.Jobs.SetStateChangeSink(sink)
	e := &execution{transferred: make(chan struct{})}
	a := &Authority{Options: Options{Store: store, Owner: owner, Logger: log}, live: map[seam.JobTarget]*execution{target: e}, closed: make(chan struct{})}
	command := seam.JobDetachCommand{CommandID: "detach", Target: admission.Waiter.JobWaiterTarget, Actor: seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "p", HostID: "h"}}}
	got, err := a.Detach(ctx, command)
	if err != nil || got.Waiter.State != seam.JobWaiterTransferred {
		t.Fatalf("saved transfer %+v: %v", got, err)
	}
	if sink.err != nil {
		t.Fatal(sink.err)
	}
	select {
	case <-e.transferred:
	default:
		t.Fatal("foreground transfer was not observed")
	}
	page, err := store.ActionPage(ctx, target, "", 10)
	if err != nil || page.IncompleteReason != seam.JobReplayPriorTargetUnknown {
		t.Fatalf("damaged history was not qualified: %+v %v", page, err)
	}
	h.Jobs.SetStateChangeSink(nil)
	assertActionDamageRetained(t, path)
	reopened := jobs.NewStore(h, log)
	replay, err := reopened.TransferWaiter(ctx, command, owner)
	if err != nil || replay.Action.Receipt.ReceiptID != got.Action.Receipt.ReceiptID {
		t.Fatalf("reopened transfer %+v: %v", replay, err)
	}
}
