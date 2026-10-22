package jobs

import (
	"context"
	"log/slog"
	"path/filepath"
	"reflect"
	"testing"

	_ "github.com/jeffpierce/gormlin/internal/browser/ownership"
	_ "github.com/jeffpierce/gormlin/internal/config"
	_ "github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	_ "github.com/jeffpierce/gormlin/internal/usage"
)

func TestSettleAtomicallyFinalizesPendingActionsAcrossReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "jobs.db")
	l, err := ledger.Open(ctx, path, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = l.Migrate(ctx); err != nil {
		_ = l.Close()
		t.Fatal(err)
	}
	store := NewStore(l, slog.Default())
	principal, host := seam.NewOpaqueID(), seam.NewOpaqueID()
	owner := seam.HostProcessIdentity{MachineID: "machine", PID: 41, CreationToken: "owner"}
	producer := seam.JobProducer{PrincipalID: principal, HostID: host,
		Kind: "test", ConversationID: seam.NewOpaqueID(), StandingAgentID: seam.NewOpaqueID(),
		OperationID: seam.NewOpaqueID(), ToolCallID: seam.NewOpaqueID(), ConfigRevision: seam.ConfigRevisionInt(1)}
	admission, err := store.Admit(ctx, seam.JobStartIntent{Producer: producer,
		Command: seam.JobCommand{Command: "bounded-test"}, RequestDigest: "digest", Owner: owner})
	if err != nil {
		_ = l.Close()
		t.Fatal(err)
	}
	if _, err = store.BeginLaunch(ctx, admission.Job.JobTarget, owner); err != nil {
		_ = l.Close()
		t.Fatal(err)
	}
	process := seam.HostProcessIdentity{MachineID: "machine", PID: 42, CreationToken: "process"}
	running, err := store.MarkRunning(ctx, admission.Job.JobTarget, owner, process)
	if err != nil {
		_ = l.Close()
		t.Fatal(err)
	}
	actor := seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: principal, HostID: host},
		OperationID: seam.NewOpaqueID(), ToolCallID: seam.NewOpaqueID()}
	first, err := store.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: running.JobTarget,
		CommandID: seam.NewOpaqueID(), ExpectedRevision: running.ControlRevision, Actor: actor})
	if err != nil {
		_ = l.Close()
		t.Fatal(err)
	}
	secondActor := actor
	secondActor.OperationID, secondActor.ToolCallID = seam.NewOpaqueID(), seam.NewOpaqueID()
	second, err := store.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: running.JobTarget,
		CommandID: seam.NewOpaqueID(), ExpectedRevision: first.Job.ControlRevision, Actor: secondActor})
	if err != nil {
		_ = l.Close()
		t.Fatal(err)
	}
	alreadyFinal, err := store.SetAction(ctx, running.JobTarget, first.Action.Receipt.CommandID, owner, seam.JobActionStopped, "already-observed")
	if err != nil {
		_ = l.Close()
		t.Fatal(err)
	}
	code := int64(1)
	if _, err = store.Settle(ctx, running.JobTarget, owner, seam.JobSettlement{Outcome: seam.JobCancelled,
		ReasonCode: "cancelled", Exit: &seam.JobProcessExit{RootExited: true, RootExitCode: &code, GroupEmpty: true}}); err != nil {
		_ = l.Close()
		t.Fatal(err)
	}
	if err = l.Close(); err != nil {
		t.Fatal(err)
	}
	l, err = ledger.Open(ctx, path, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	store = NewStore(l, slog.Default())
	actions, err := store.Actions(ctx, running.JobTarget)
	if err != nil {
		t.Fatal(err)
	}
	if len(actions) != 2 {
		t.Fatalf("retained action count changed: %#v", actions)
	}
	byReceipt := make(map[seam.OpaqueID]seam.JobAction, len(actions))
	for _, action := range actions {
		byReceipt[action.Receipt.ReceiptID] = action
	}
	// CreatedAt can tie; Actions then sorts by random receipt ID, not admission
	// order. Verify each immutable receipt rather than its incidental row index.
	retainedFirst, found := byReceipt[first.Action.Receipt.ReceiptID]
	if !found || !reflect.DeepEqual(retainedFirst, alreadyFinal) {
		t.Fatalf("already-final action changed: got=%#v want=%#v", retainedFirst, alreadyFinal)
	}
	retainedSecond, found := byReceipt[second.Action.Receipt.ReceiptID]
	if !found || !reflect.DeepEqual(retainedSecond.Receipt, second.Action.Receipt) || retainedSecond.State != seam.JobActionStopped || retainedSecond.ReasonCode != "job_cancelled_group_stopped" {
		t.Fatalf("pending action was not atomically finalized with its original receipt: %#v", retainedSecond)
	}
	job, err := store.Get(ctx, running.JobTarget)
	if err != nil || job.State != seam.JobTerminal || job.Outcome != seam.JobCancelled {
		t.Fatalf("terminal job was not retained: job=%#v err=%v", job, err)
	}
}
