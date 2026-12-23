package dagcontrol_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const stillOpen = "is still open: your last turn ended without task_complete."

// wantOneWake checks that the run's parent got exactly one result for the task.
func wantOneWake(t *testing.T, r *turnRig, count int) {
	t.Helper()
	r.until("the parent's results", func() bool { return len(r.wakes()) >= count })
	time.Sleep(100 * time.Millisecond) // a second wake would follow the first at once
	if got := r.wakes(); len(got) != count {
		t.Fatalf("the parent was woken %d times, want %d:\n%s", len(got), count, strings.Join(got, "\n"))
	}
}

func wantTurns(t *testing.T, r *turnRig, key string, count int) []turnSeen {
	t.Helper()
	turns := r.provider.seen(key)
	if len(turns) != count {
		t.Fatalf("task %s ran %d turns, want %d: %+v", key, len(turns), count, turns)
	}
	return turns
}

func TestWorkerThatStopsEarlyIsNudgedAndFinishes(t *testing.T) {
	r := openTurnRig(t, t.TempDir(), map[string][]reply{"play": {
		{text: "Continue playing next night."},
		{calls: []seam.ToolCall{call("web_search", `{}`)}},
		{calls: []seam.ToolCall{complete("Played all seven nights.")}},
		{text: "Done."},
	}})
	id := r.submit(seam.DAGTaskSpec{Key: "play"})
	task := r.untilState(id, "play", "completed")
	turns := wantTurns(t, r, "play", 2)
	if !strings.Contains(turns[0].input, "call task_complete with your report") {
		t.Fatalf("the brief does not say how the task ends: %q", turns[0].input)
	}
	if !strings.HasPrefix(turns[1].input, `Your task "Task play" `+stillOpen) || strings.Contains(turns[1].input, "BRIEF") || strings.Contains(turns[1].input, "This is turn") {
		t.Fatalf("second turn's input = %q", turns[1].input)
	}
	// The host's message is the task's own work, never the operator's.
	if o := turns[1].origin; o == nil || o.Kind != "work" || !tools.IsJobsWorker(o) || turns[1].conversation != turns[0].conversation || turns[1].model != turns[0].model {
		t.Fatalf("second turn = %+v, first = %+v", turns[1], turns[0])
	}
	transcript, err := r.conversations.LoadTranscript(r.ctx, turns[1].conversation)
	if err != nil || len(transcript.Entries) != 2 {
		t.Fatalf("transcript: %v, %d entries", err, len(transcript.Entries))
	}
	if p := transcript.Entries[1].Provenance; p == nil || p.Kind != seam.TranscriptSourceAutomated || p.ProducerKind != seam.DAGRunWorkProducerKind {
		t.Fatalf("the host's message is stored with provenance %+v", p)
	}
	if !slices.Contains(turns[0].tools, seam.TaskCompleteTool) {
		t.Fatalf("task_complete was not offered from the first request: %v", turns[0].tools)
	}
	if len(task.Attempts) != 1 || task.Attempts[0].Turn != 2 || task.Attempts[0].MaxTurns != 0 {
		t.Fatalf("attempts = %+v", task.Attempts)
	}
	wantOneWake(t, r, 1)
	r.until("the parent's turn", func() bool { return strings.Contains(r.parentText(), "Played all seven nights.") })
	for _, turn := range r.provider.seen("") {
		if slices.Contains(turn.tools, seam.TaskCompleteTool) {
			t.Fatal("task_complete was offered outside a Jobs worker")
		}
	}
}

func TestWorkerThatNeverFinishesEndsAfterThreeTurnsWithoutProgress(t *testing.T) {
	idle := reply{text: "Continue playing next night."}
	r := openTurnRig(t, t.TempDir(), map[string][]reply{
		"play": {idle, idle, {calls: []seam.ToolCall{call("web_search", `{}`)}}, idle, idle, {calls: []seam.ToolCall{call("missing", `{}`)}}, idle, idle, idle},
		"next": {idle},
	})
	id := r.submit(seam.DAGTaskSpec{Key: "play"}, seam.DAGTaskSpec{Key: "next", DependsOn: []string{"play"}})
	task := r.untilState(id, "play", "failed")
	// Turn 3 made progress, so the count starts again: turns 4 (a refused call), 5 and 6 are the three.
	wantTurns(t, r, "play", 6)
	if task.Reason != "not_finished: no_progress" || task.Attempts[0].Turn != 6 {
		t.Fatalf("reason %q, turn %d", task.Reason, task.Attempts[0].Turn)
	}
	wantOneWake(t, r, 1)
	r.until("the parent's turn", func() bool {
		return strings.Contains(r.parentText(), "3 turns in a row ended without a successful tool call")
	})
	if len(r.provider.seen("next")) != 0 || r.task(id, "next").State == "completed" {
		t.Fatal("a dependent started on unfinished work")
	}
}

func TestMaxTurns(t *testing.T) {
	work := reply{calls: []seam.ToolCall{call("web_search", `{}`)}}
	for name, limit := range map[string]int{"one": 1, "three": 3} {
		t.Run(name, func(t *testing.T) {
			r := openTurnRig(t, t.TempDir(), map[string][]reply{"play": {work, {text: "One."}, work, {text: "Two."}, work, {text: "Three."}, work, {text: "Four."}}})
			id := r.submit(seam.DAGTaskSpec{Key: "play", MaxTurns: limit})
			task := r.untilState(id, "play", "failed")
			turns := wantTurns(t, r, "play", limit)
			if task.Reason != "not_finished: max_turns" || task.Attempts[0].Turn != limit || task.Attempts[0].MaxTurns != limit {
				t.Fatalf("reason %q, attempt %+v", task.Reason, task.Attempts[0])
			}
			if limit == 3 && !strings.HasSuffix(turns[1].input, " This is turn 2 of 3.") {
				t.Fatalf("second turn's input = %q", turns[1].input)
			}
			wantOneWake(t, r, 1)
			r.until("the parent's turn", func() bool { return strings.Contains(r.parentText(), "without task_complete and max_turns is") })
		})
	}
}

// A worker often writes its full report first and is then nudged only for the
// call. The parent and the dependent still get that report, once, at the end.
func TestReportSurvivesWhenTheLeverIsCalledAlone(t *testing.T) {
	release := make(chan struct{})
	r := openTurnRig(t, t.TempDir(), map[string][]reply{
		"build": {
			{text: "FULL REPORT: branch x, commit y, all checks passed."},
			{calls: []seam.ToolCall{complete("First wording.")}, wait: release},
			{calls: []seam.ToolCall{complete("Built it.")}},
			{text: "Done."},
		},
		"use": {{calls: []seam.ToolCall{complete("Used it.")}}, {text: "Used."}},
	})
	id := r.submit(seam.DAGTaskSpec{Key: "build"}, seam.DAGTaskSpec{Key: "use", DependsOn: []string{"build"}})
	r.until("the second turn", func() bool { return len(r.provider.seen("build")) == 2 })
	if task := r.task(id, "build"); task.State != "running" || task.Attempts[0].Turn != 2 {
		t.Fatalf("between turns the task reads %s, turn %d", task.State, task.Attempts[0].Turn)
	}
	if r.task(id, "use").CurrentAttemptID != "" || len(r.wakes()) != 0 {
		t.Fatal("a dependent started, or the parent was woken, before task_complete")
	}
	close(release)
	r.untilState(id, "use", "completed")
	input := r.provider.seen("use")[0].input
	for _, want := range []string{"Built it.", "FULL REPORT: branch x, commit y, all checks passed."} {
		if !strings.Contains(input, want) {
			t.Fatalf("the dependent's input lacks %q:\n%s", want, input)
		}
		r.until("the parent to receive "+want, func() bool { return strings.Contains(r.parentText(), want) })
	}
	if strings.Contains(input, "First wording.") || strings.Count(input, "Built it.") != 1 {
		t.Fatalf("a replaced or repeated report reached the dependent:\n%s", input)
	}
	wantOneWake(t, r, 2)
}

func TestReviewerFinishesWithItsVerdict(t *testing.T) {
	r := openTurnRig(t, t.TempDir(), map[string][]reply{
		"build": {{calls: []seam.ToolCall{complete("Built it.")}}, {text: "Done."}},
		"check": {
			{calls: []seam.ToolCall{complete("Looks right.")}}, {text: "It looks right."},
			{calls: []seam.ToolCall{call("dag", `{"action":"log_verdict","decision":"accept","text":"Correct."}`)}}, {text: "Accepted."},
		},
	})
	id := r.submit(seam.DAGTaskSpec{Key: "build"}, seam.DAGTaskSpec{Key: "check", DependsOn: []string{"build"}, Reviews: "build"})
	task := r.untilState(id, "check", "completed")
	turns := wantTurns(t, r, "check", 2) // task_complete without a verdict is refused; the verdict finishes
	if !strings.Contains(turns[1].input, "ended without dag log_verdict.") || strings.Contains(turns[1].input, "task_complete") {
		t.Fatalf("the reviewer's second turn = %q", turns[1].input)
	}
	if v := task.Attempts[0].Verdict; v == nil || v.Decision != "accept" {
		t.Fatalf("verdict = %+v", v)
	}
	r.until("the run to complete", func() bool { return r.run(id).State == "completed" })
}

func TestQueuedSteerTakesThePlaceOfTheNudge(t *testing.T) {
	release := make(chan struct{})
	r := openTurnRig(t, t.TempDir(), map[string][]reply{"play": {
		{text: "Stopping here.", wait: release},
		{calls: []seam.ToolCall{complete("Did it the new way.")}}, {text: "Done."},
	}})
	id := r.submit(seam.DAGTaskSpec{Key: "play"})
	r.until("the first turn", func() bool { return len(r.provider.seen("play")) == 1 })
	r.steer("play", "Do it the new way.")
	close(release)
	r.untilState(id, "play", "completed")
	turns := wantTurns(t, r, "play", 2)
	if !strings.Contains(turns[1].input, "Do it the new way.") || strings.Contains(turns[1].input, stillOpen) || !tools.IsJobsWorker(turns[1].origin) {
		t.Fatalf("second turn = %+v", turns[1])
	}
	wantOneWake(t, r, 1)
}

func TestNativeWorkerContinuesInItsThread(t *testing.T) {
	r := openTurnRig(t, t.TempDir(), map[string][]reply{"play": {
		{text: "FULL REPORT from the native worker."},
		{text: "Done.", calls: []seam.ToolCall{complete("Native work finished.")}},
	}}, nativeWorkers)
	id := r.submit(seam.DAGTaskSpec{Key: "play"})
	r.untilState(id, "play", "completed")
	turns := wantTurns(t, r, "play", 2)
	if turns[1].conversation != turns[0].conversation || turns[0].session != "" || turns[1].session == "" || !slices.Contains(turns[0].tools, seam.TaskCompleteTool) || !strings.Contains(turns[1].input, stillOpen) {
		t.Fatalf("turns = %+v", turns)
	}
	r.until("the parent's report", func() bool {
		return strings.Contains(r.parentText(), "Native work finished.") && strings.Contains(r.parentText(), "FULL REPORT from the native worker.")
	})
	wantOneWake(t, r, 1)
}

// The call ends the task. A provider that fails on the closing message after it
// must not have the finished work done again.
func TestAFailureAfterTaskCompleteLeavesTheTaskFinished(t *testing.T) {
	r := openTurnRig(t, t.TempDir(), map[string][]reply{
		"build": {
			{calls: []seam.ToolCall{complete("Built it.")}},
			{fail: &seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider, Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
				Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: "the closing message was refused"}},
		},
		"use": {{calls: []seam.ToolCall{complete("Used it.")}}, {text: "Used."}},
	})
	id := r.submit(seam.DAGTaskSpec{Key: "build"}, seam.DAGTaskSpec{Key: "use", DependsOn: []string{"build"}})
	r.untilState(id, "use", "completed")
	task := r.untilState(id, "build", "completed")
	if len(task.Attempts) != 1 || task.Attempts[0].Turn != 1 {
		t.Fatalf("attempts = %+v", task.Attempts)
	}
	if turns := r.provider.seen("use"); len(turns) != 1 || !strings.Contains(turns[0].input, "Built it.") {
		t.Fatalf("the dependent did not get the report: %+v", turns)
	}
	wantOneWake(t, r, 2)
	r.until("the parent's turn", func() bool { return strings.Contains(r.parentText(), "Built it.") })
}
