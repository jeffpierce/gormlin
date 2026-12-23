package dagcontrol_test

import (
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
	s := openSteerRig(t, t.TempDir(), map[string][]reply{"play": append([]reply{{wait: make(chan struct{})}}, finishesNewWay()...)})
	id := s.submit(seam.DAGTaskSpec{Key: "play"})
	s.until("the first turn", func() bool { return len(s.provider.seen("play")) == 1 })
	s.usage.close()
	first := s.operation(id, "play")
	one := s.steers(first, "forceful", "FIRST")
	second := s.unsent(id, "play", first)
	two := s.steers(first, "forceful", "SECOND")
	s.unsent(id, "play", second)
	s.usage.open()
	s.untilState(id, "play", "completed")
	turn := wantTurns(t, s.turnRig, "play", 2)[1]
	wantOnceInOrder(t, turn.input, "FIRST", "SECOND")
	s.wantDelivered(turn.conversation, one, two)
}
