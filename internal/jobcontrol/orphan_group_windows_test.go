//go:build windows

package jobcontrol

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/joboutput"
	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A job whose owner is gone and whose recorded root is gone settles once. The
// group cannot outlive the host that created it, so the record leaves the
// active set instead of being held and rechecked for the life of the host.
func TestRecoverSettlesOrphanWhoseRootIsGone(t *testing.T) {
	ctx := context.Background()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(t.TempDir(), quiet)
	if err != nil {
		t.Fatal(err)
	}
	store := jobs.NewStore(h, quiet)
	machine, err := hostprocess.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// This host's machine, pids that cannot be running: the recorded owner and
	// the recorded root are both gone.
	owner := seam.HostProcessIdentity{MachineID: machine.MachineID, PID: 0x7ffffff0, CreationToken: "13300000000000000"}
	root := seam.HostProcessIdentity{MachineID: machine.MachineID, PID: 0x7ffffff1, CreationToken: "13300000000000000"}
	intent := seam.JobStartIntent{Owner: owner, Producer: seam.JobProducer{Kind: "agent", ConversationID: "c", StandingAgentID: "a", OperationID: "o", ToolCallID: "t", ConfigRevision: seam.ConfigRevisionString("1")}}
	admitted, err := store.Admit(ctx, intent)
	if err != nil {
		t.Fatal(err)
	}
	target := admitted.Job.JobTarget
	if _, err = store.BeginLaunch(ctx, target, owner); err != nil {
		t.Fatal(err)
	}
	if _, err = store.MarkRunning(ctx, target, owner, root); err != nil {
		t.Fatal(err)
	}
	capture := &lineCapture{}
	a, err := New(Options{Store: store, OutputStore: joboutput.NewStore(h, objects.Store{Root: t.TempDir()}, store, quiet), Launcher: noLauncher{},
		Owner: machine,
		Observe: func(context.Context, seam.HostProcessIdentity) seam.HostProcessObservation {
			return seam.HostProcessObservation{State: "dead", Reason: "pid_absent"}
		},
		KillOrphan: jobprocess.KillOrphan,
		Logger:     slog.New(capture)})
	if err != nil {
		t.Fatal(err)
	}
	result, err := a.Recover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if result.Interrupted != 1 || result.Held != 0 {
		t.Fatalf("recovery %+v: the orphan record was held instead of settled", result)
	}
	job, err := store.Get(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if job.State != seam.JobTerminal || job.Outcome != seam.JobInterrupted {
		t.Fatalf("job %v outcome %q: %v", job.State, job.Outcome, err)
	}
	if job.ReasonCode != "orphan_group_ended_after_owner_exit" {
		t.Fatalf("reason code %q does not name the orphan ending", job.ReasonCode)
	}
	if got := capture.count(slog.LevelInfo, "orphaned job process reconciled"); got != 1 {
		t.Fatalf("the settle receipt was logged %d times, want 1 (%v)", got, capture.lines)
	}
	if got := capture.count(slog.LevelWarn, "orphaned job process unresolved"); got != 0 {
		t.Fatalf("the settled orphan was warned about %d times (%v)", got, capture.lines)
	}
	// The record left the active set: a later pass has nothing to revisit and
	// logs nothing more about it.
	result, err = a.Recover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if result.Inspected != 0 || result.Held != 0 || result.Interrupted != 0 {
		t.Fatalf("second pass %+v: the settled record was revisited", result)
	}
	if got := capture.count(slog.LevelInfo, "orphaned job process reconciled"); got != 1 {
		t.Fatalf("the settle receipt was logged %d times after the second pass, want 1 (%v)", got, capture.lines)
	}
	if got := capture.count(slog.LevelWarn, "orphaned job process unresolved"); got != 0 {
		t.Fatalf("the settled orphan was warned about %d times after the second pass (%v)", got, capture.lines)
	}
}
