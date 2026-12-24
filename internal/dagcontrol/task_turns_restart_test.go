package dagcontrol_test

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const (
	restartRoot = "GORMLIN_TASK_TURN_RESTART_ROOT"
	restartWhen = "GORMLIN_TASK_TURN_RESTART_WHEN"
	restartOwn  = "GORMLIN_TASK_TURN_OWN_PROCESS"
)

// stopDuringTask is the process that dies: between two turns, or in the second.
func stopDuringTask(root string) {
	if os.Getenv(restartWhen) == "cut" {
		stopAfterCut(root)
	}
	t := &processTB{}
	if strings.HasPrefix(os.Getenv(restartWhen), "notice") {
		noticeProcess(t, root, os.Getenv(restartWhen))
	}
	held := &heldTurns{}
	block := make(chan struct{})
	script := []reply{{text: "FULL REPORT before the restart."}, {text: "never", wait: block}}
	if os.Getenv(restartWhen) == "closing" { // the second turn calls task_complete and is cut in its closing message
		script = []reply{script[0], {calls: []seam.ToolCall{complete("Built it all.")}}, script[1]}
	}
	r := openTurnRig(t, root, map[string][]reply{"play": script}, func(r *turnRig) { r.turns = held })
	tasks := []seam.DAGTaskSpec{{Key: "play"}}
	if os.Getenv(restartWhen) == "closing" {
		tasks = append(tasks, seam.DAGTaskSpec{Key: "use", DependsOn: []string{"play"}})
	}
	id := r.submit(tasks...)
	r.until("the gap between turns", func() bool {
		return held.wasAsked() && strings.Contains(r.logs.String(), "msg=conversation.child.wake_suppressed")
	})
	if when := os.Getenv(restartWhen); when == "mid-turn" || when == "closing" || when == "typed" {
		if when == "typed" {
			r.steer("play", "RENAME THE TABLE ONCE.")
		}
		held.release()
		r.conversations.SignalTaskTurn()
		r.until("the second turn", func() bool {
			return len(r.provider.seen("play")) == 2 && r.provider.took("play", len(script))
		})
	}
	if action, stopped := strings.CutPrefix(os.Getenv(restartWhen), "answered "); stopped {
		r.answeredStop(id, action)
	}
	if os.Getenv(restartWhen) == "goal" {
		if tag, err := r.store.TagRunToGoal(r.ctx, seam.GoalRunTag{RunID: id, GoalID: "goal", GoalRevision: 1, PrincipalID: r.endpoint.PrincipalID, OperationID: "tagging"}); err != nil || !tag.Added {
			t.Fatal(err)
		}
	}
	if os.Getenv(restartWhen) == "steer" {
		r.steer("play", "Do it the new way.")
	}
	if err := r.homes.Jobs.FlushActiveSet(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}

// processTB fails the helper process the way a test would fail.
type processTB struct{ testing.TB }

func (*processTB) Helper()        {}
func (*processTB) Cleanup(func()) {}
func (*processTB) Error(args ...any) {
	println("helper error")
}
func (*processTB) Fatal(args ...any) {
	for _, a := range args {
		if err, ok := a.(error); ok {
			println(err.Error())
		}
	}
	os.Exit(3)
}
func (*processTB) Fatalf(format string, args ...any) {
	println(format)
	for _, a := range args {
		if s, ok := a.(string); ok {
			println(s)
		}
	}
	os.Exit(3)
}

// ownProcess runs the calling test again in a process of its own and reports
// true there. A process reads its principal and puts its queued input back once,
// so a test about those cannot share one with another test.
func ownProcess(t *testing.T) bool {
	t.Helper()
	if os.Getenv(restartOwn) != "" {
		return true
	}
	again := exec.Command(os.Args[0], "-test.run=^"+strings.ReplaceAll(t.Name(), "/", "$/^")+"$", "-test.count=1")
	again.Env = append(os.Environ(), restartOwn+"=1")
	if out, err := again.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return false
}

func afterRestart(t *testing.T, when string, script []reply, options ...rigOption) (*turnRig, seam.OpaqueID) {
	t.Helper()
	root := t.TempDir()
	first := exec.Command(os.Args[0], "-test.run=^$")
	first.Env = append(os.Environ(), restartRoot+"="+root, restartWhen+"="+when)
	if out, err := first.CombinedOutput(); err != nil {
		t.Fatalf("first process: %v\n%s", err, out)
	}
	r := openTurnRig(t, root, map[string][]reply{"play": script}, options...)
	runs, _, err := r.store.ScanRuns(r.ctx, 0, 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs after the restart: %v %+v", err, runs)
	}
	r.provider.mu.Lock()
	r.provider.keys[r.run(runs[0].RunID).Tasks[0].Attempts[0].Child.ConversationID] = "play"
	r.provider.keys[runs[0].Parent.ConversationID] = ""
	r.provider.mu.Unlock()
	r.parent.ConversationID = runs[0].Parent.ConversationID
	return r, runs[0].RunID
}

func TestRestartBetweenTurnsGoesOnWithOneNudge(t *testing.T) {
	r, id := afterRestart(t, "between", []reply{{calls: []seam.ToolCall{complete("Finished after the restart.")}}, {text: "Done."}})
	task := r.untilState(id, "play", "completed")
	turns := wantTurns(t, r, "play", 1)
	if !strings.Contains(turns[0].input, stillOpen) || len(task.Attempts) != 1 || task.Attempts[0].Turn != 2 {
		t.Fatalf("turn after the restart = %+v, attempts = %+v", turns[0], task.Attempts)
	}
	wantOneWake(t, r, 1)
	r.until("the parent's report", func() bool {
		return strings.Contains(r.parentText(), "Finished after the restart.") && strings.Contains(r.parentText(), "FULL REPORT before the restart.")
	})
	if n := strings.Count(r.logs.String(), "msg=conversation.child.task_resumed"); n != 1 {
		t.Fatalf("the task was resumed %d times", n)
	}
}

func TestRestartInsideALaterTurnStaysInterrupted(t *testing.T) {
	r, id := afterRestart(t, "mid-turn", []reply{{text: "Must not run."}})
	r.untilState(id, "play", "interrupted")
	time.Sleep(100 * time.Millisecond)
	wantTurns(t, r, "play", 0)
}

// The Jobs service can read the run before the start settled its workers. A
// worker cut off in a turn is not one between two turns to it either.
func TestACutTurnIsNotResumedBeforeTheStartSettledIt(t *testing.T) {
	r, id := afterRestart(t, "mid-turn", []reply{{text: "Must not run."}}, func(r *turnRig) {
		r.early = func(r *turnRig) {
			runs, _, err := r.store.ScanRuns(r.ctx, 0, 10)
			if err != nil || len(runs) != 1 {
				t.Fatalf("runs before the settlement: %v %+v", err, runs)
			}
			// The service's own pass may be on the run at the same moment.
			r.until("a whole pass before the settlement", func() bool { return r.store.Reconcile(r.ctx, runs[0].RunID) == nil })
		}
	})
	r.untilState(id, "play", "interrupted")
	wantTurns(t, r, "play", 0)
}

func TestSteerQueuedBeforeARestartTakesThePlaceOfTheNudge(t *testing.T) {
	// The queue comes back in the executor's first pass, after it read the work;
	// the task is resumed by the DAG service, before that pass or after it.
	for _, first := range []string{"queue", "task"} {
		t.Run(first, func(t *testing.T) {
			if !ownProcess(t) {
				return
			}
			ready := make(chan struct{})
			if first == "queue" {
				close(ready)
			}
			r, id := afterRestart(t, "steer", []reply{{calls: []seam.ToolCall{complete("Did it the new way.")}}, {text: "Done."}}, func(r *turnRig) { r.ready = ready })
			if first == "task" {
				r.until("the task to be resumed", func() bool { return strings.Contains(r.logs.String(), "msg=conversation.child.task_resumed") })
				close(ready)
			}
			r.untilState(id, "play", "completed")
			turns := wantTurns(t, r, "play", 1)
			if !strings.Contains(turns[0].input, "Do it the new way.") || strings.Contains(turns[0].input, stillOpen) || !tools.IsJobsWorker(turns[0].origin) {
				t.Fatalf("turn after the restart = %+v", turns[0])
			}
			wantOneWake(t, r, 1)
		})
	}
}

// A task whose goal was paused over a restart waits for the goal, and a cancel
// while it waits ends it.
func TestPausedGoalOverARestart(t *testing.T) {
	if !ownProcess(t) {
		return
	}
	for _, end := range []string{"resume", "cancel"} {
		t.Run(end, func(t *testing.T) {
			r, id := afterRestart(t, "goal", []reply{{calls: []seam.ToolCall{complete("Finished after the pause.")}}, {text: "Done."}})
			origin := r.task(id, "play").Attempts[0].WorkOriginID
			if next, err := r.store.NextTaskTurn(r.ctx, origin); err != nil || next.Wait != "goal_state_unavailable" || next.Message != "" {
				t.Fatalf("before the goal owner connects: next=%+v err=%v", next, err)
			}
			goal := &goalStates{state: seam.GoalPaused}
			r.store.SetGoalStateReader(goal)
			r.until("the task to wait for its goal", func() bool {
				return r.store.Reconcile(r.ctx, id) == nil && r.task(id, "play").Reason == seam.CauseGoalNotActive
			})
			if task := r.task(id, "play"); task.State != "running" {
				t.Fatalf("a waiting task reads %s", task.State)
			}
			r.conversations.SignalTaskTurn()
			r.until("the executor to ask again", func() bool { return strings.Contains(r.logs.String(), "msg=\"jobs task turn waits\"") })
			time.Sleep(100 * time.Millisecond)
			wantTurns(t, r, "play", 0) // neither the next turn nor the brief again
			if end == "cancel" {
				if _, err := r.service.ControlDAG(r.ctx, seam.DAGTaskCommand{Endpoint: r.endpoint, CommandID: seam.NewOpaqueID(), Action: seam.DAGActionCancel, RunID: id, TaskID: r.task(id, "play").TaskID}); err != nil {
					t.Fatal(err)
				}
				r.untilState(id, "play", "cancelled")
				wantTurns(t, r, "play", 0)
				wantOneWake(t, r, 1)
				return
			}
			goal.set(seam.GoalActive)
			r.until("the pass a goal write causes", func() bool { return r.store.Reconcile(r.ctx, id) == nil })
			r.untilState(id, "play", "completed")
			wantTurns(t, r, "play", 1)
			wantOneWake(t, r, 1)
		})
	}
}
