package dag

import (
	"context"
	"encoding/json"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestMergeConflictPersistsOrderedInputsAndNotificationDebt(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	s := &Store{homes: h, log: slog.New(slog.DiscardHandler)}
	dep := &taskDoc{ID: "dependent", State: "ready"}
	base := gitworktree.Base{Repo: "repo", Ref: "refs/heads/main", Commit: strings.Repeat("0", 40)}
	run := &runDoc{RunID: "run", State: "running", CreatedAt: now(), WorktreeBase: &base, Tasks: []*taskDoc{dep}}
	for _, id := range []seam.OpaqueID{"first", "conflicting", "later"} {
		task := &taskDoc{ID: id, State: "completed", Current: "attempt-" + id}
		task.Attempts = []*attemptDoc{{ID: task.Current, State: "completed", Worktree: &worktreeDoc{Branch: "gormlin/run/" + string(id)}}}
		run.Tasks = append(run.Tasks, task)
		run.Edges = append(run.Edges, edgeDoc{Parent: id, Child: dep.ID})
	}
	if err := s.insert(run); err != nil {
		t.Fatal(err)
	}
	inputs, _, err := predecessorStartInputs(run, dep)
	if err != nil {
		t.Fatal(err)
	}
	for i := range inputs {
		inputs[i].Tip = strings.Repeat(string(rune('a'+i)), 40)
	}
	pair := &gitworktree.StartConflictError{Index: 1, Task: "conflicting", Into: strings.Repeat("d", 40), Tip: inputs[1].Tip, Files: []string{"conflict.txt"}}
	save := func(store *Store, observed []MergeConflictPredecessor) *mergeConflictDoc {
		t.Helper()
		refusal, err := newMergeConflict(run, dep, observed, pair, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.retainMergeConflict(ctx, run.RunID, dep.ID, refusal); err != nil {
			t.Fatal(err)
		}
		return refusal.record
	}
	readSaved := func() *runDoc {
		t.Helper()
		job, err := h.Jobs.Read(string(run.RunID))
		if err != nil {
			t.Fatal(err)
		}
		var saved runDoc
		if err := json.Unmarshal(job.Body, &saved); err != nil {
			t.Fatal(err)
		}
		return &saved
	}
	first := save(s, inputs)
	initial := readSaved()
	if held := initial.task(dep.ID); held.State != "held" || !strings.HasPrefix(held.Reason, causeDependencyMergeConflict) ||
		!first.NotificationOwed || !reflect.DeepEqual(held.MergeConflict, first) {
		t.Fatalf("hold and debt were not saved together: %+v", held)
	}

	reloaded := &Store{homes: h, log: slog.New(slog.DiscardHandler)}
	pair.Into = strings.Repeat("e", 40) // the same fold produced a new synthetic SHA
	if next := save(reloaded, inputs); next.ID != first.ID {
		t.Fatalf("same inputs produced a new identity: %s, want %s", next.ID, first.ID)
	}
	if after := readSaved(); after.Revision != initial.Revision || !reflect.DeepEqual(after.task(dep.ID).MergeConflict, first) {
		t.Fatal("repeating the hold replaced its original pair")
	}

	changed := append([]MergeConflictPredecessor(nil), inputs...)
	changed[2].Tip = strings.Repeat("f", 40) // even a tip after the conflict belongs to its identity
	next := save(reloaded, changed)
	if after := readSaved(); next.ID == first.ID || !reflect.DeepEqual(after.task(dep.ID).MergeConflict, next) {
		t.Fatal("a changed live snapshot did not replace the hold")
	}
	if _, err := reloaded.stopRun(ctx, seam.DAGTaskCommand{RunID: run.RunID, CommandID: "stop"}); err != nil {
		t.Fatal(err)
	}
	save(reloaded, changed) // a late conflict observation must not undo Stop
	if stopped := readSaved(); !stopped.StopRequested || stopped.task(dep.ID).State != "cancelled" || stopped.task(dep.ID).MergeConflict != nil {
		t.Fatal("Stop left a notification owed or the hold was revived")
	}
}
