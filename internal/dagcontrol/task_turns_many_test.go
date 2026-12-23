package dagcontrol_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A worker with more turns than one page of outcome sources held ends its task
// once, with the report of the turn that called task_complete. The sources are
// ordered by random ids, so where the last turn lands differs per run: a pass
// that sees only 25 of them fails a run in two or three, and never comes
// through all of these. The runs share no process state, so they go side by side.
func TestTaskCompleteAfterManyTurns(t *testing.T) {
	for _, last := range []int{30, 36, 40} {
		for run := range 5 {
			t.Run(fmt.Sprintf("turn %d run %d", last, run), func(t *testing.T) {
				t.Parallel()
				if ownProcess(t) {
					finishInTurn(t, last)
				}
			})
		}
	}
}

// The sources of this one fill more than one page of the largest size.
func TestTaskCompleteAfterMoreTurnsThanTheLargestPage(t *testing.T) {
	t.Parallel()
	if ownProcess(t) {
		finishInTurn(t, 104)
	}
}

func finishInTurn(t *testing.T, last int) {
	var script []reply
	for turn := 1; turn < last; turn++ {
		if turn%3 == 0 { // three turns in a row without a tool call would end the task
			script = append(script, reply{calls: []seam.ToolCall{call("web_search", `{}`)}})
		}
		script = append(script, reply{text: fmt.Sprintf("Night %d played.", turn)})
	}
	report := fmt.Sprintf("Finished in turn %d.", last)
	script = append(script, reply{calls: []seam.ToolCall{complete(report)}}, reply{text: "Done."}, reply{text: "TURN AFTER task_complete"})
	r := openTurnRig(t, t.TempDir(), map[string][]reply{
		"play": script,
		"next": {{calls: []seam.ToolCall{complete("Used it.")}}, {text: "Used."}},
	})
	id := r.submit(seam.DAGTaskSpec{Key: "play"}, seam.DAGTaskSpec{Key: "next", DependsOn: []string{"play"}})
	for turn := 1; turn <= last; turn++ {
		r.until(fmt.Sprintf("turn %d", turn), func() bool { return len(r.provider.seen("play")) >= turn })
	}
	r.untilState(id, "next", "completed")
	wantOneWake(t, r, 2) // one for each task
	if n := len(r.provider.seen("play")); n != last {
		t.Fatalf("the task ran %d turns, want %d", n, last)
	}
	task := r.task(id, "play")
	if a := task.Attempts; task.State != "completed" || len(a) != 1 || a[0].Turn != last || len(a[0].Results) != last {
		t.Fatalf("task %s after %d attempts, turn %d with %d results, want turn %d", task.State, len(a), a[0].Turn, len(a[0].Results), last)
	}
	for turn, result := range task.Attempts[0].Results {
		if result.Turn != turn+1 || result.Open != (turn+1 < last) {
			t.Fatalf("result %d = %+v", turn+1, result)
		}
	}
	input := r.provider.seen("next")[0].input
	if !strings.Contains(input, report) || strings.Contains(input, "TURN AFTER") {
		t.Fatalf("the dependent did not get the final report:\n%s", input)
	}
	r.until("the parent's report", func() bool { return strings.Contains(r.parentText(), report) })
}

// A next turn follows the newest turn only. While that one runs, or has ended
// and is not captured yet, the open result of the turn before it starts nothing.
func TestNoTurnIsOwedBehindANewerOne(t *testing.T) {
	release := make(chan struct{})
	r := openTurnRig(t, t.TempDir(), map[string][]reply{"play": {{text: "Later."}, {calls: []seam.ToolCall{complete("Finished.")}, wait: release}, {text: "Done."}}})
	id := r.submit(seam.DAGTaskSpec{Key: "play"})
	r.until("the second turn", func() bool { return len(r.provider.seen("play")) == 2 })
	origin := r.provider.seen("play")[1].origin.Work.WorkOriginID
	if open, isOpen := r.conversations.OpenTaskTurn(origin); isOpen {
		t.Fatalf("turn %d reads as the open one while turn 2 runs", open.TaskTurn.Turn)
	}
	if next, err := r.store.NextTaskTurn(r.ctx, origin); err != nil || next.Wait != "task_not_open" {
		t.Fatalf("next turn while turn 2 runs = %+v, %v", next, err)
	}
	close(release)
	r.untilState(id, "play", "completed")
	wantTurns(t, r, "play", 2)
}
