package jobcontrol

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func createDamagedActionHistory(t *testing.T, root string, target seam.JobTarget) string {
	t.Helper()
	dir := filepath.Join(root, "jobs", "command", string(target.JobID)+".actions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "history.jsonl")
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestNewCancelReachesOwnedProcessAfterOpaqueActionTail(t *testing.T) {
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
	path := createDamagedActionHistory(t, h.Files.Root(), target)
	process := &observedStopProcess{stopped: make(chan struct{})}
	e := &execution{job: admission.Job, process: process, launchCancel: func() {}, ready: make(chan struct{}), done: make(chan struct{})}
	close(e.ready)
	a := &Authority{Options: Options{Store: store, Owner: owner, Logger: log}, live: map[seam.JobTarget]*execution{target: e}, closed: make(chan struct{})}
	command := seam.JobCancelCommand{JobTarget: target, CommandID: "new-stop"}
	got, err := a.Cancel(ctx, command)
	if err != nil || len(got.Action.Receipt.ReplayIdentityUncertainties) == 0 {
		t.Fatalf("qualified Stop admission: %+v %v", got, err)
	}
	select {
	case <-process.stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not reach owned process")
	}
	a.controls.Wait()
	assertActionDamageRetained(t, path)
	reopened := jobs.NewStore(h, log)
	page, err := reopened.ActionPage(ctx, target, "", 10)
	if err != nil || page.IncompleteReason != seam.JobReplayPriorTargetUnknown || len(page.Actions) != 1 || page.Actions[0].Receipt.ReceiptID != got.Action.Receipt.ReceiptID {
		t.Fatalf("reopened history: %+v %v", page, err)
	}
	replay, err := reopened.AdmitCancel(ctx, command)
	if err != nil || !replay.Replayed || replay.Action.Receipt.ReceiptID != got.Action.Receipt.ReceiptID {
		t.Fatalf("reopened replay: %+v %v", replay, err)
	}
}

func TestNewDetachTransfersAfterOpaqueActionTail(t *testing.T) {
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
	path := createDamagedActionHistory(t, h.Files.Root(), target)
	e := &execution{transferred: make(chan struct{})}
	a := &Authority{Options: Options{Store: store, Owner: owner, Logger: log}, live: map[seam.JobTarget]*execution{target: e}, closed: make(chan struct{})}
	command := seam.JobDetachCommand{CommandID: "new-detach", Target: admission.Waiter.JobWaiterTarget, Actor: seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "p", HostID: "h"}}}
	got, err := a.Detach(ctx, command)
	if err != nil || got.Waiter.State != seam.JobWaiterTransferred || len(got.Action.Receipt.ReplayIdentityUncertainties) == 0 {
		t.Fatalf("qualified Detach: %+v %v", got, err)
	}
	select {
	case <-e.transferred:
	default:
		t.Fatal("Detach did not release the waiter")
	}
	assertActionDamageRetained(t, path)
	reopened := jobs.NewStore(h, log)
	replay, err := reopened.TransferWaiter(ctx, command, owner)
	if err != nil || replay.Action.Receipt.ReceiptID != got.Action.Receipt.ReceiptID {
		t.Fatalf("reopened Detach: %+v %v", replay, err)
	}
}
