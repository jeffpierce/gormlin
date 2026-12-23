package dagcontrol_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobcontrol"
	"github.com/jeffpierce/gormlin/internal/joboutput"
	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/exec"
)

const longCommandRelease = "GORMLIN_LONG_COMMAND_RELEASE"

// TestLongCommandProcess is the command the worker runs: it lasts until the
// release file is there.
func TestLongCommandProcess(t *testing.T) {
	release := os.Getenv(longCommandRelease)
	if release == "" {
		return
	}
	for end := time.Now().Add(time.Minute); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(release); err == nil {
			return
		}
	}
}

func realCommands(r *turnRig) {
	r.tools = append(r.tools, func(registry *tools.Registry) {
		store := jobs.NewStore(r.homes, r.log)
		commands, err := jobcontrol.New(jobcontrol.Options{Store: store, OutputStore: joboutput.NewStore(r.homes, objects.Store{}, store, r.log), Sources: r.conversations,
			Launcher: jobprocess.NewWithLogger(r.log), Owner: seam.HostProcessIdentity{MachineID: "machine", PID: uint32(os.Getpid()), CreationToken: "test"}, Logger: r.log})
		if err != nil {
			r.t.Fatal(err)
		}
		r.commands = commands
		r.t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_ = commands.Close(ctx)
		})
		commands.SetInputWaiting(func(operation seam.OpaqueID) bool { return r.messages.InputWaits(operation) })
		registry.RegisterRich(exec.Definition(), exec.HandlerWithJobs(nil, exec.Table{}, nil, nil, commands))
	})
}

// A correction does not wait for the ten-minute command it is about: the worker
// reads it in the same turn while the command still runs. The same holds for
// what the person typed before the command started.
func TestAMessageIsReadWhileTheCommandStillRuns(t *testing.T) {
	for _, sender := range []string{"steer", "typed"} {
		t.Run(sender, func(t *testing.T) {
			release := filepath.Join(t.TempDir(), "release")
			t.Setenv(longCommandRelease, release)
			args, _ := json.Marshal(exec.Params{Command: os.Args[0], Args: []string{"-test.run=^TestLongCommandProcess$"}})
			writing, reading := make(chan struct{}), make(chan struct{})
			s := openSteerRig(t, t.TempDir(), map[string][]reply{"play": {{calls: []seam.ToolCall{call("exec", string(args))}, wait: writing},
				{calls: []seam.ToolCall{complete("Did it the new way.")}, wait: reading}, {text: "Done."}}}, realCommands)
			t.Cleanup(func() { _ = os.WriteFile(release, nil, 0o600) })
			id := s.submit(seam.DAGTaskSpec{Key: "play"})
			operation := s.operation(id, "play")
			s.until("the first request", func() bool { return len(s.provider.seen("play")) == 1 })
			if sender == "typed" {
				s.turnRig.steer("play", newWay)
			}
			close(writing)
			actor := seam.JobControlActor{Endpoint: s.endpoint}
			var command seam.JobWaiter
			s.until("the command", func() bool {
				waiters, err := s.commands.ListForeground(s.ctx, actor, operation)
				if err == nil && len(waiters) == 1 {
					command = waiters[0]
				}
				return command.JobID != ""
			})
			if sender == "steer" {
				got := s.agentSteers(operation, newWay)
				if got.Error != nil || got.Disposition != seam.LiveDispositionMoved || len(got.Command.MovedJobIDs) != 1 || got.Command.MovedJobIDs[0] != command.JobID {
					t.Fatalf("receipt = %+v, command %+v, error %+v", got, got.Command, got.Error)
				}
			}
			s.until("the worker to read the message", func() bool {
				s.provider.mu.Lock()
				defer s.provider.mu.Unlock()
				return strings.Contains(s.provider.added["play"], newWay)
			})
			status, err := s.commands.Status(s.ctx, actor, command.JobTarget)
			if err != nil || status.Job.State == seam.JobTerminal || status.Job.CancelRequested {
				t.Fatalf("the command does not run on: %+v %v", status.Job, err)
			}
			close(reading)
			s.untilState(id, "play", "completed")
			wantTurns(t, s.turnRig, "play", 1)
		})
	}
}
