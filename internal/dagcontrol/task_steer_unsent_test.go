package dagcontrol_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A worker's turn can wait a long time before its first request leaves: for the
// account's pace, a cooldown, a limit. These tests steer it there.

func TestWorkersSteeredBeforeTheirFirstRequestKeepTheirBriefs(t *testing.T) {
	script, tasks := map[string][]reply{}, []seam.DAGTaskSpec{}
	for _, key := range strings.Split("abcdefgh", "") {
		script[key] = finishesNewWay()
		tasks = append(tasks, seam.DAGTaskSpec{Key: key})
	}
	s := openSteerRig(t, t.TempDir(), script)
	s.usage.close()
	id := s.submit(tasks...)
	sent := map[string]seam.OpaqueID{}
	for _, task := range tasks {
		sent[task.Key] = s.steers(s.unsent(id, task.Key, ""), "forceful", "CORRECTION "+task.Key)
	}
	s.usage.open()
	for _, task := range tasks {
		ended := s.untilState(id, task.Key, "completed")
		turn := wantTurns(t, s.turnRig, task.Key, 1)[0]
		wantOnceInOrder(t, turn.input, "BRIEF "+task.Key+".", "CORRECTION "+task.Key)
		if turn.history != "" || len(ended.Attempts) != 1 || ended.Attempts[0].Turn != 2 {
			t.Fatalf("task %s: history %q, attempts %+v", task.Key, turn.history, ended.Attempts)
		}
		s.wantDelivered(turn.conversation, sent[task.Key])
	}
}

// The brief of a task has the results of the tasks before it.
func TestASteeredBriefKeepsTheResultsBeforeIt(t *testing.T) {
	closing := make(chan struct{})
	s := openSteerRig(t, t.TempDir(), map[string][]reply{"build": {{calls: []seam.ToolCall{complete("BUILT THE BRIDGE")}}, {text: "Done.", wait: closing}}, "use": finishesNewWay()})
	id := s.submit(seam.DAGTaskSpec{Key: "build"}, seam.DAGTaskSpec{Key: "use", DependsOn: []string{"build"}})
	s.until("the first task's closing message", func() bool { return s.provider.took("build", 2) })
	s.usage.close()
	close(closing)
	s.steers(s.unsent(id, "use", ""), "forceful", newWay)
	s.usage.open()
	s.untilState(id, "use", "completed")
	input := wantTurns(t, s.turnRig, "use", 1)[0].input
	wantOnceInOrder(t, input, "BRIEF use.", newWay)
	wantOnceInOrder(t, input, "BUILT THE BRIDGE", newWay)
}

// In a cooldown one worker's request was refused and the other's never left.
// The history has the first one's brief; the second one's has to be carried.
func TestASteerDuringACooldownKeepsTheBrief(t *testing.T) {
	refused := func() []reply { return append([]reply{{limited: 4 * time.Second}}, finishesNewWay()...) }
	s := openSteerRig(t, t.TempDir(), map[string][]reply{"one": refused(), "two": refused()})
	id := s.submit(seam.DAGTaskSpec{Key: "one"}, seam.DAGTaskSpec{Key: "two"})
	first := map[string]seam.OpaqueID{"one": s.operation(id, "one"), "two": s.operation(id, "two")}
	var left, stayed string
	s.until("one worker to be refused and the other to wait for the cooldown", func() bool {
		left, stayed = "one", "two"
		if len(s.provider.seen("one")) == 0 {
			left, stayed = "two", "one"
		}
		return len(s.provider.seen(left)) == 1 && strings.Contains(s.logs.String(), `msg="message: provider route cooldown wait" receipt=true module=message operation_id=`+string(first[stayed]))
	})
	s.provider.mu.Lock()
	s.provider.script[stayed] = finishesNewWay()
	s.provider.mu.Unlock()
	s.chat(id, stayed)
	s.steers(first[left], "forceful", newWay)
	s.steers(first[stayed], "forceful", newWay)
	s.untilState(id, left, "completed")
	s.untilState(id, stayed, "completed")
	wantOnceInOrder(t, wantTurns(t, s.turnRig, stayed, 1)[0].input, "BRIEF "+stayed+".", newWay)
	second := wantTurns(t, s.turnRig, left, 2)[1]
	wantOnceInOrder(t, second.input, newWay)
	wantOnceInOrder(t, second.history, "BRIEF "+left+".")
	if strings.Contains(second.input, "BRIEF") {
		t.Fatalf("the worker got its brief twice: %q", second.input)
	}
}

func TestASecondSteerKeepsTheFirst(t *testing.T) {
	never := make(chan struct{})
	for name, c := range map[string]struct{ briefSent, native bool }{"brief sent": {briefSent: true}, "brief not sent": {}, "native, brief sent": {briefSent: true, native: true}, "native, brief not sent": {native: true}} {
		t.Run(name, func(t *testing.T) {
			var options []rigOption
			script := finishesNewWay()
			if c.native {
				options, script = append(options, nativeWorkers), []reply{{text: "Done.", calls: script[0].calls}}
			}
			var first seam.OpaqueID
			if c.briefSent {
				script = append([]reply{{wait: never}}, script...)
			}
			s := openSteerRig(t, t.TempDir(), map[string][]reply{"play": script}, options...)
			if !c.briefSent {
				s.usage.close()
			}
			id := s.submit(seam.DAGTaskSpec{Key: "play"})
			if c.briefSent {
				s.until("the first turn", func() bool { return len(s.provider.seen("play")) == 1 })
				s.usage.close()
				first = s.operation(id, "play")
			} else {
				first = s.unsent(id, "play", "")
			}
			one := s.steers(first, "forceful", "FIRST")
			second := s.unsent(id, "play", first)
			two := s.steers(first, "forceful", "SECOND")
			s.unsent(id, "play", second)
			s.usage.open()
			s.untilState(id, "play", "completed")
			if !c.briefSent {
				turn := wantTurns(t, s.turnRig, "play", 1)[0]
				wantOnceInOrder(t, turn.input, "BRIEF play.", "FIRST", "SECOND")
				s.wantDelivered(turn.conversation, one, two)
				return
			}
			turn := wantTurns(t, s.turnRig, "play", 2)[1]
			wantOnceInOrder(t, turn.input, "FIRST", "SECOND")
			if strings.Contains(turn.input, "BRIEF") || strings.Contains(turn.history, "FIRST") {
				t.Fatalf("input %q\nhistory %q", turn.input, turn.history)
			}
			s.wantDelivered(turn.conversation, one, two)
		})
	}
}

// What the person typed and the answer to a question are carried like a steer,
// in front of what came after them.
func TestASteerKeepsTypedTextAndAHoldAnswer(t *testing.T) {
	held, release := &heldTurns{}, make(chan struct{})
	s := openSteerRig(t, t.TempDir(), map[string][]reply{"play": append([]reply{{text: "I asked.", wait: release}}, finishesNewWay()...)},
		func(r *turnRig) { r.turns, r.parked = held, "hold-call" })
	id := s.submit(seam.DAGTaskSpec{Key: "play"})
	s.until("the first turn", func() bool { return len(s.provider.seen("play")) == 1 })
	first := s.operation(id, "play")
	if _, err := s.store.BeginHold(s.ctx, seam.DAGWorkerIdentity{OperationID: first, ToolCallID: s.parked, StandingAgentID: seam.StandingAgentID,
		ConfigRevision: seam.ConfigRevisionInt(int64(s.task(id, "play").Attempts[0].ConfigRevision)), Origin: *s.provider.seen("play")[0].origin}, seam.DAGHoldRequest{Question: "Which colour?"}); err != nil {
		t.Fatal(err)
	}
	close(release)
	s.until("the gap between turns", held.wasAsked)
	ruling, err := s.store.RuleHold(s.ctx, seam.DAGHoldRulingCommand{Endpoint: s.endpoint, CommandID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(), RunID: id, TaskID: s.task(id, "play").TaskID, Action: "reply", Reply: "Use the blue one."})
	if err != nil || !ruling.Applied {
		t.Fatalf("ruling = %+v, %v", ruling, err)
	}
	s.steer("play", "TYPED BEFORE")
	graceful := s.agentSteers(first, "graceful", "GRACEFUL").CommandID // an agent's, which waits behind what a person typed
	s.until("the steering chat to be idle", s.parentIdle)
	s.usage.close()
	held.release()
	s.conversations.SignalTaskTurn()
	second := s.unsent(id, "play", first)
	s.steer("play", "TYPED AFTER")
	forceful := s.steers(first, "forceful", "FORCEFUL")
	s.unsent(id, "play", second)
	s.usage.open()
	s.untilState(id, "play", "completed")
	turn := wantTurns(t, s.turnRig, "play", 2)[1]
	wantOnceInOrder(t, turn.input, "Use the blue one.", "TYPED BEFORE", "GRACEFUL", "TYPED AFTER", "FORCEFUL")
	s.wantDelivered(turn.conversation, graceful, forceful)
}

// A request that left is in the history, whether the provider took it or not:
// the next turn carries nothing of it.
func TestASteerAfterTheRequestLeftCarriesNothing(t *testing.T) {
	never := make(chan struct{})
	for name, cut := range map[string]reply{"taken": {wait: never}, "not taken yet": {wait: never, unanswered: true}} {
		t.Run(name, func(t *testing.T) {
			s := openSteerRig(t, t.TempDir(), map[string][]reply{"play": append([]reply{cut, cut}, finishesNewWay()...)})
			id := s.submit(seam.DAGTaskSpec{Key: "play"})
			s.until("the first request", func() bool { return len(s.provider.seen("play")) == 1 })
			first := s.operation(id, "play")
			one := s.steers(first, "forceful", "FIRST")
			s.until("the second request", func() bool { return len(s.provider.seen("play")) == 2 })
			two := s.steers(first, "forceful", "SECOND")
			s.untilState(id, "play", "completed")
			turn := wantTurns(t, s.turnRig, "play", 3)[2]
			wantOnceInOrder(t, turn.history, "BRIEF play.", "FIRST")
			wantOnceInOrder(t, turn.input, "SECOND")
			if strings.Contains(turn.input, "BRIEF") || strings.Contains(turn.input, "FIRST") {
				t.Fatalf("the worker got something twice: %q", turn.input)
			}
			s.wantDelivered(turn.conversation, one, two)
		})
	}
}

// Text a running turn took at a tool round is part of that turn: when a steer
// cuts it off before its next request, the history has the text.
func TestASteerKeepsTextTakenAtAToolRound(t *testing.T) {
	release := make(chan struct{})
	s := openSteerRig(t, t.TempDir(), map[string][]reply{"play": append([]reply{{calls: []seam.ToolCall{call("web_search", `{}`)}, wait: release}}, finishesNewWay()...)})
	id := s.submit(seam.DAGTaskSpec{Key: "play"})
	s.until("the first request", func() bool { return len(s.provider.seen("play")) == 1 })
	first := s.operation(id, "play")
	graceful := s.steers(first, "graceful", "GRACEFUL")
	s.usage.close()
	close(release)
	s.unsent(id, "play", "")
	forceful := s.steers(first, "forceful", "FORCEFUL")
	s.unsent(id, "play", first)
	s.usage.open()
	s.untilState(id, "play", "completed")
	turn := wantTurns(t, s.turnRig, "play", 2)[1]
	wantOnceInOrder(t, turn.history+turn.input, "BRIEF play.", "GRACEFUL", "FORCEFUL")
	s.wantDelivered(turn.conversation, graceful, forceful)
}

// stopAfterUnsentTurns is the process that dies in the gap after two turns that
// never sent their request.
func stopAfterUnsentTurns(root string) {
	t, held := &processTB{}, &heldTurns{open: true}
	s := openSteerRig(t, root, map[string][]reply{"play": {{text: "Must not run."}}}, func(r *turnRig) { r.turns = held })
	s.usage.close()
	id := s.submit(seam.DAGTaskSpec{Key: "play"})
	first := s.unsent(id, "play", "")
	s.steers(first, "forceful", "FIRST")
	s.unsent(id, "play", first)
	held.hold()
	s.steers(first, "forceful", "SECOND")
	s.until("the gap between turns", func() bool {
		return held.wasAsked() && strings.Count(s.logs.String(), "msg=conversation.child.wake_suppressed") >= 2
	})
	if err := s.homes.Jobs.FlushActiveSet(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}

func TestAnUnsentBriefSurvivesARestart(t *testing.T) {
	if !ownProcess(t) {
		return
	}
	r, id := afterRestart(t, "unsent", finishesNewWay())
	r.untilState(id, "play", "completed")
	wantOnceInOrder(t, wantTurns(t, r, "play", 1)[0].input, "BRIEF play.", "FIRST", "SECOND")
	if task := r.task(id, "play"); len(task.Attempts) != 1 || task.Attempts[0].Turn != 3 {
		t.Fatalf("attempts = %+v", task.Attempts)
	}
	wantOneWake(t, r, 1)
}
