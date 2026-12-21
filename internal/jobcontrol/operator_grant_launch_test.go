package jobcontrol

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/joboutput"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Park the run after durable admission/claim but before the native launcher.
type parkedGrantOutput struct {
	seam.JobOutputRepository
	entered chan struct{}
	resume  chan struct{}
}

func (p parkedGrantOutput) Open(ctx context.Context, target seam.JobTarget, owner seam.HostProcessIdentity) (seam.JobOutputCapture, error) {
	close(p.entered)
	select {
	case <-p.resume:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return p.JobOutputRepository.Open(ctx, target, owner)
}

type grantLaunchSpy struct{ calls atomic.Int32 }

func (l *grantLaunchSpy) Start(context.Context, seam.JobProcessSpec, seam.JobOutputSink) (seam.JobProcess, error) {
	l.calls.Add(1)
	return nil, errors.New("fixture launcher invoked")
}

func TestAdmittedBackgroundJobRechecksGrantBeforeLaunch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	store := jobs.NewStore(h, log)
	output := parkedGrantOutput{
		JobOutputRepository: joboutput.NewStore(h, objects.Store{Root: t.TempDir()}, store, log),
		entered:             make(chan struct{}), resume: make(chan struct{}),
	}
	launcher := &grantLaunchSpy{}
	a, err := New(Options{Store: store, Sources: testSources{}, OutputStore: output, Launcher: launcher,
		Owner: seam.HostProcessIdentity{MachineID: "machine", PID: 1, CreationToken: "host"}, Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		if err := a.Close(c); err != nil {
			t.Errorf("close job authority: %v", err)
		}
	})
	var revoked atomic.Bool
	var checks atomic.Int32
	admitted, err := a.Start(ctx, seam.JobStartIntent{Producer: seam.JobProducer{Kind: "agent", ConversationID: "c", StandingAgentID: "a",
		OperationID: "operation", ToolCallID: "tool", PrincipalID: "p", HostID: "h", ConfigRevision: seam.ConfigRevisionString("1")}},
		seam.JobProcessSpec{Executable: "fixture", BeforeLaunch: func(context.Context) error {
			checks.Add(1)
			if revoked.Load() {
				return seam.TypedError{Code: "ERR-OPERATOR-GRANT-REVOKED", Message: "The operator took back permission to run this command."}
			}
			return nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-output.entered:
	case <-ctx.Done():
		t.Fatal("job did not reach launch preparation")
	}
	e := a.lookup(admitted.Job.JobTarget)
	if e == nil {
		t.Fatal("no live owner while launch is held")
	}
	revoked.Store(true)
	close(output.resume)
	select {
	case <-e.done:
	case <-ctx.Done():
		t.Fatal("job did not settle")
	}
	row, err := store.Get(ctx, admitted.Job.JobTarget)
	if err != nil {
		t.Fatal(err)
	}
	if launcher.calls.Load() != 0 || checks.Load() != 1 || row.State != seam.JobTerminal || row.Outcome != seam.JobFailed ||
		row.ReasonCode != seam.JobOperatorGrantRefusedBeforeLaunch || row.Process != nil ||
		row.Cause != "The operator took back permission to run this command." {
		t.Fatalf("launch calls=%d grant checks=%d state=%s outcome=%s reason=%s process=%+v cause=%q",
			launcher.calls.Load(), checks.Load(), row.State, row.Outcome, row.ReasonCode, row.Process, row.Cause)
	}
}
