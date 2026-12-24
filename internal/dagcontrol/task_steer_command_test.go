package dagcontrol_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobcontrol"
	"github.com/jeffpierce/gormlin/internal/joboutput"
	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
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

// childGoal is a goal that holds the automatic work of one worker's
// conversation while it is not active.
type childGoal struct {
	*goalStates
	child atomic.Value // seam.OpaqueID
}

func (*childGoal) CaptureGoalExecution(context.Context, seam.GoalExecutionCapture) (seam.GoalExecutionCaptureReply, error) {
	return seam.GoalExecutionCaptureReply{}, nil
}

func (*childGoal) GoalExecutionForOperation(context.Context, seam.OpaqueID) (seam.GoalExecutionCaptureReply, error) {
	return seam.GoalExecutionCaptureReply{}, nil
}

func (g *childGoal) HoldGoalChildConversation(ctx context.Context, conversation seam.OpaqueID) (seam.OpaqueID, seam.GoalState, bool, error) {
	state, _ := g.GoalLifecycleState(ctx, "goal")
	if child, _ := g.child.Load().(seam.OpaqueID); conversation != child || state == seam.GoalActive {
		return "", "", false, nil
	}
	return "goal", state, true, nil
}

func (*childGoal) SubscribeGoalWrites() *statewatch.Signal { return statewatch.NewSignal() }

// No tool boundary of a worker whose goal is held takes an agent's steer. One
// that waits on a command is cut: the command runs on, and the text opens the
// first turn after the goal is resumed. What the person types is still read in
// the running turn.
func TestAMessageToAWorkerWhoseGoalIsHeldWhileItsCommandRuns(t *testing.T) {
	for _, c := range []struct {
		name  string
		state seam.GoalState
		typed bool
	}{{"steer, paused", seam.GoalPaused, false}, {"steer, out of budget", seam.GoalBudgetExhausted, false}, {"typed, paused", seam.GoalPaused, true}} {
		t.Run(c.name, func(t *testing.T) {
			release := filepath.Join(t.TempDir(), "release")
			t.Setenv(longCommandRelease, release)
			args, _ := json.Marshal(exec.Params{Command: os.Args[0], Args: []string{"-test.run=^TestLongCommandProcess$"}})
			goal, reading := &childGoal{goalStates: &goalStates{state: seam.GoalActive}}, make(chan struct{})
			// The second reply is for a request of the first turn: a steered
			// worker's turn may still send one while it is being cut.
			s := openSteerRig(t, t.TempDir(), map[string][]reply{"play": {{calls: []seam.ToolCall{call("exec", string(args))}},
				{calls: []seam.ToolCall{complete("Did it the new way.")}, wait: reading}, {text: "Done."}}}, realCommands, func(r *turnRig) { r.goals = goal })
			t.Cleanup(func() { _ = os.WriteFile(release, nil, 0o600) })
			s.store.SetGoalStateReader(goal)
			id := s.submit(seam.DAGTaskSpec{Key: "play"})
			operation := s.operation(id, "play")
			goal.child.Store(s.chat(id, "play"))
			if tag, err := s.store.TagRunToGoal(s.ctx, seam.GoalRunTag{RunID: id, GoalID: "goal", GoalRevision: 1, PrincipalID: s.endpoint.PrincipalID, OperationID: "tagging"}); err != nil || !tag.Added {
				t.Fatalf("tag: %+v %v", tag, err)
			}
			actor := seam.JobControlActor{Endpoint: s.endpoint}
			var command seam.JobWaiter
			s.until("the command", func() bool {
				waiters, err := s.commands.ListForeground(s.ctx, actor, operation)
				if err == nil && len(waiters) == 1 {
					command = waiters[0]
				}
				return command.JobID != ""
			})
			goal.set(c.state)
			runsOn := func() {
				t.Helper()
				status, err := s.commands.Status(s.ctx, actor, command.JobTarget)
				if err != nil || status.Job.State == seam.JobTerminal || status.Job.CancelRequested {
					t.Fatalf("the command does not run on: %+v %v", status.Job, err)
				}
			}
			read := func() bool {
				s.provider.mu.Lock()
				defer s.provider.mu.Unlock()
				return strings.Contains(s.provider.added["play"], newWay)
			}
			if c.typed {
				s.turnRig.steer("play", newWay)
				s.until("the worker to read the message", read)
				runsOn()
				goal.set(seam.GoalActive)
				close(reading)
				s.untilState(id, "play", "completed")
				wantTurns(t, s.turnRig, "play", 1)
				return
			}
			got := s.agentSteers(operation, newWay)
			s.wantCut(got)
			if len(got.Command.MovedJobIDs) != 1 || got.Command.MovedJobIDs[0] != command.JobID {
				t.Fatalf("moved %v, want %s", got.Command.MovedJobIDs, command.JobID)
			}
			s.until("the task to wait for its goal", func() bool { return s.task(id, "play").Reason == seam.CauseGoalNotActive })
			time.Sleep(100 * time.Millisecond)
			runsOn()
			wantTurns(t, s.turnRig, "play", 1)
			if read() {
				t.Fatal("the turn that was cut took the steer")
			}
			s.provider.mu.Lock()
			s.provider.script["play"] = finishesNewWay()
			s.provider.mu.Unlock()
			goal.set(seam.GoalActive)
			if err := s.store.Reconcile(s.ctx, id); err != nil {
				t.Fatal(err)
			}
			s.untilState(id, "play", "completed")
			if turns := wantTurns(t, s.turnRig, "play", 2); strings.Count(turns[1].input, newWay) != 1 {
				t.Fatalf("second turn = %+v", turns[1])
			}
		})
	}
}
