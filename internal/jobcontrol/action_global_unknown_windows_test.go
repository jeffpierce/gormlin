package jobcontrol

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A local owned process, not a provider or a user's process. The test creates
// it hidden and always waits for it before returning.
type localStopProcess struct {
	cmd     *exec.Cmd
	stopped chan error
}

func (*localStopProcess) Identity() seam.HostProcessIdentity { return seam.HostProcessIdentity{} }
func (p *localStopProcess) Terminate(context.Context) error {
	err := p.cmd.Process.Kill()
	p.stopped <- err
	return err
}
func (*localStopProcess) Wait(context.Context) (seam.JobProcessExit, error) {
	return seam.JobProcessExit{}, nil
}
func (*localStopProcess) Close() error { return nil }

// An unrelated unreadable job cannot block this exact target's Stop. Its
// actual local process must exit, while the receipt and reopened history keep
// the unresolved cross-job identity qualification.
func TestGlobalUnknownCancelStopsOwnedLocalProcess(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	owner := seam.HostProcessIdentity{MachineID: "m", PID: 17, CreationToken: "host"}
	store := jobs.NewStore(h, log)
	makeJob := func(operation string) seam.JobRecord {
		t.Helper()
		result, err := store.Admit(ctx, seam.JobStartIntent{Owner: owner, Producer: seam.JobProducer{OperationID: seam.OpaqueID(operation), ToolCallID: "tool", PrincipalID: "p", HostID: "h"}})
		if err != nil {
			t.Fatal(err)
		}
		return result.Job
	}
	damaged, target := makeJob("damaged"), makeJob("target")
	damagedPath := filepath.Join(h.Files.Root(), "jobs", string(damaged.JobID)+".json")
	if err = os.WriteFile(damagedPath, []byte("{unreadable"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "Start-Sleep -Seconds 120")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	process := &localStopProcess{cmd: cmd, stopped: make(chan error, 1)}
	e := &execution{job: target, process: process, launchCancel: func() {}, ready: make(chan struct{}), done: make(chan struct{})}
	close(e.ready)
	a := &Authority{Options: Options{Store: store, Owner: owner, Logger: log}, live: map[seam.JobTarget]*execution{target.JobTarget: e}, closed: make(chan struct{})}
	command := seam.JobCancelCommand{JobTarget: target.JobTarget, CommandID: "new-stop", Actor: seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "p", HostID: "h"}}}
	result, err := a.Cancel(ctx, command)
	if err != nil || !slices.Contains(result.Action.Receipt.ReplayIdentityUncertainties, seam.JobReplayPriorGlobalUnknown) {
		t.Fatalf("qualified Stop admission %+v: %v", result, err)
	}
	select {
	case err = <-process.stopped:
		if err != nil {
			t.Fatalf("terminate owned local process: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not reach the owned local process")
	}
	_ = cmd.Wait()
	if cmd.ProcessState == nil || !cmd.ProcessState.Exited() {
		t.Fatal("owned local process did not exit")
	}
	a.controls.Wait()
	reopened := jobs.NewStore(h, log)
	page, err := reopened.ActionPage(ctx, target.JobTarget, "", 10)
	if err != nil || len(page.Actions) != 1 || page.Actions[0].Receipt.ReceiptID != result.Action.Receipt.ReceiptID ||
		!slices.Contains(page.Actions[0].Receipt.ReplayIdentityUncertainties, seam.JobReplayPriorGlobalUnknown) {
		t.Fatalf("qualified receipt did not survive reopen: %+v, %v", page, err)
	}
	if raw, err := os.ReadFile(damagedPath); err != nil || string(raw) != "{unreadable" {
		t.Fatalf("unrelated damaged bytes changed: %q, %v", raw, err)
	}
}
