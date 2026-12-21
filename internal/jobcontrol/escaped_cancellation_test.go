package jobcontrol

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/joboutput"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type escapedCancellationFixture struct {
	done                    chan struct{}
	once                    sync.Once
	released, ordinaryClose atomic.Int32
}

func (p *escapedCancellationFixture) Start(_ context.Context, _ seam.JobProcessSpec, sink seam.JobOutputSink) (seam.JobProcess, error) {
	sink(seam.JobStdout, []byte("before cancel\n"))
	return p, nil
}
func (*escapedCancellationFixture) Identity() seam.HostProcessIdentity {
	return seam.HostProcessIdentity{MachineID: "machine", PID: 2, CreationToken: "child"}
}
func (p *escapedCancellationFixture) Terminate(context.Context) error {
	p.once.Do(func() { close(p.done) })
	return nil
}
func (p *escapedCancellationFixture) Wait(ctx context.Context) (seam.JobProcessExit, error) {
	select {
	case <-p.done:
		return seam.JobProcessExit{RootExited: true, EscapedSurvived: []string{"42:survivor.exe"}, ObservedAt: time.Now()}, nil
	case <-ctx.Done():
		return seam.JobProcessExit{}, ctx.Err()
	}
}
func (p *escapedCancellationFixture) Close() error {
	p.ordinaryClose.Add(1)
	return errors.New("survivor still running")
}
func (p *escapedCancellationFixture) ObserveCleanup(ctx context.Context) (seam.JobProcessExit, error) {
	exit, err := p.Wait(ctx)
	if err == nil {
		err = errors.New("survivor still running")
	}
	return exit, err
}
func (p *escapedCancellationFixture) EscapedCancellationObserved() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}
func (p *escapedCancellationFixture) ReleaseEscapedCancellationHandles() error {
	p.released.Add(1)
	return nil
}

func TestBoundedEscapeCancellationSettlesWithoutReleasingLiveResources(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	store := jobs.NewStore(h, log)
	p := &escapedCancellationFixture{done: make(chan struct{})}
	a, err := New(Options{Store: store, Sources: testSources{}, OutputStore: joboutput.NewStore(h, objects.Store{Root: t.TempDir()}, store, log), Launcher: p,
		Owner: seam.HostProcessIdentity{MachineID: "machine", PID: 1, CreationToken: "host"}, Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		shutdownCtx, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		_ = a.Close(shutdownCtx)
	})
	temp := t.TempDir()
	marker := filepath.Join(temp, "still-in-use")
	if err = os.WriteFile(marker, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	var releaseCalls atomic.Int32
	spec := seam.JobProcessSpec{Executable: "fixture", TempDir: temp, Release: func() { releaseCalls.Add(1); _ = os.Remove(marker) }}
	admitted, err := a.Start(ctx, seam.JobStartIntent{Producer: seam.JobProducer{Kind: "agent", ConversationID: "c", StandingAgentID: "a",
		OperationID: "operation", ToolCallID: "tool", PrincipalID: "p", HostID: "h", ConfigRevision: seam.ConfigRevisionString("1")}}, spec)
	if err != nil {
		t.Fatal(err)
	}
	e := a.lookup(admitted.Job.JobTarget)
	select {
	case <-e.ready:
	case <-ctx.Done():
		t.Fatal("owned process not ready")
	}
	if _, err = a.Cancel(ctx, stopper(admitted.Job.JobTarget, "stop")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-e.done:
	case <-ctx.Done():
		t.Fatal("owner did not settle")
	}
	row, err := store.Get(ctx, admitted.Job.JobTarget)
	if err != nil {
		t.Fatal(err)
	}
	if row.State != seam.JobTerminal || row.Outcome != seam.JobInterrupted || row.ReasonCode != "escaped_descendants_survived_cancel" ||
		!row.CancelRequested || row.Exit == nil || row.Exit.GroupEmpty || !row.Exit.RootExited ||
		len(row.Exit.EscapedSurvived) != 1 || row.Exit.EscapedSurvived[0] != "42:survivor.exe" || !strings.Contains(row.Cause, "42:survivor.exe") {
		t.Fatalf("want durable interrupted survivor outcome with no group-empty claim: state=%s outcome=%s exit=%+v cause=%q reason=%q", row.State, row.Outcome, row.Exit, row.Cause, row.ReasonCode)
	}
	if row.Output == nil || !row.Output.Closed || row.Output.DrainComplete || row.Output.RetainedBytes == 0 {
		t.Fatalf("observed output did not close with partial coverage: %+v", row.Output)
	}
	if p.released.Load() != 1 || p.ordinaryClose.Load() != 0 || releaseCalls.Load() != 0 {
		t.Fatalf("observer handles=%d ordinary close=%d release launch=%d", p.released.Load(), p.ordinaryClose.Load(), releaseCalls.Load())
	}
	if got, err := os.ReadFile(marker); err != nil || string(got) != "keep" {
		t.Fatalf("live temp marker was lost: %q %v", got, err)
	}
	if !seam.JobResourcesRetained(row) {
		t.Fatal("unattended maintenance can delete the survivor record")
	}
	if err := h.Jobs.Delete(string(row.JobID), "test-maintenance"); errorCode(err) != seam.CodeJobDenied {
		t.Fatalf("delete did not reject retained job evidence: %v", err)
	}
}

func TestRestartDoesNotUseDeadJobObjectToEraseEscapedSurvivorEvidence(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	store := jobs.NewStore(h, log)
	dir, err := os.MkdirTemp("", sandboxTempPrefix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	marker := filepath.Join(dir, "live")
	if err = os.WriteFile(marker, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	prior := seam.HostProcessIdentity{MachineID: "machine", PID: 1, CreationToken: "previous"}
	started, err := store.Admit(ctx, seam.JobStartIntent{Owner: prior, LaunchTemp: dir,
		Producer: seam.JobProducer{Kind: "agent", ConversationID: "c", StandingAgentID: "a", OperationID: "recovery", ToolCallID: "tool", ConfigRevision: seam.ConfigRevisionString("1")}})
	if err != nil {
		t.Fatal(err)
	}
	target := started.Job.JobTarget
	if _, err = store.BeginLaunch(ctx, target, prior); err != nil {
		t.Fatal(err)
	}
	child := seam.HostProcessIdentity{MachineID: "machine", PID: 2, CreationToken: "child"}
	if _, err = store.MarkRunning(ctx, target, prior, child); err != nil {
		t.Fatal(err)
	}
	if _, err = store.MarkShutdown(ctx, target, prior); err != nil {
		t.Fatal(err)
	}
	evidence := seam.JobSettlement{Outcome: seam.JobInterrupted, Exit: &seam.JobProcessExit{RootExited: true, EscapedSurvived: []string{"42:survivor.exe"}, ObservedAt: time.Now()}}
	if _, err = store.RecordCleanup(ctx, target, prior, &child, evidence); err != nil {
		t.Fatal(err)
	}
	killed := false
	a, err := New(Options{Store: store, Sources: testSources{}, OutputStore: joboutput.NewStore(h, objects.Store{Root: t.TempDir()}, store, log), Launcher: noLauncher{},
		Owner: seam.HostProcessIdentity{MachineID: "machine", PID: 3, CreationToken: "now"}, Logger: log,
		Observe: func(context.Context, seam.HostProcessIdentity) seam.HostProcessObservation {
			return seam.HostProcessObservation{State: "dead"}
		},
		KillOrphan: func(context.Context, seam.HostProcessIdentity) (seam.OrphanOutcome, error) {
			killed = true
			return seam.OrphanOutcome{Ended: true, Cause: "group_ended_by_owner_job_close"}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	recovered, err := a.Recover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(ctx, target)
	if err != nil {
		t.Fatal(err)
	}
	if recovered.Interrupted != 1 || killed || got.Exit == nil || got.Exit.GroupEmpty || !seam.JobResourcesRetained(got) ||
		!strings.Contains(got.Cause, "42:survivor.exe") || got.State != seam.JobTerminal || got.Outcome != seam.JobInterrupted {
		t.Fatalf("restart replaced survivor witness: recovery=%+v root-probe=%t state=%s cause=%q exit=%+v", recovered, killed, got.State, got.Cause, got.Exit)
	}
	if _, err = os.Stat(marker); err != nil {
		t.Fatal("live temp marker removed", err)
	}
}
