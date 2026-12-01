package dag

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"
)

func TestMergeConflictRefreshReturnsCurrentInputsAsSuccess(t *testing.T) {
	f := newMergeResolutionFixture(t, false)
	var logs bytes.Buffer
	f.store.log = slog.New(slog.NewTextHandler(&logs, nil))

	got, err := f.store.RefreshMergeConflict(f.ctx, f.key, "refresh-current", f.qualify)
	if err != nil {
		t.Fatalf("refresh of current hold refused: %v", err)
	}
	raw, err := json.Marshal(got)
	var rendered struct {
		Outcome string                 `json:"outcome"`
		Current *MergeConflictSnapshot `json:"current_conflict"`
	}
	if err != nil || json.Unmarshal(raw, &rendered) != nil || got.Outcome != "inputs_current" ||
		rendered.Outcome != "inputs_current" || rendered.Current == nil || rendered.Current.MergeConflictKey != f.key ||
		rendered.Current.Pair.Into == "" || rendered.Current.Pair.Tip == "" ||
		!strings.Contains(string(raw), `"current_conflict"`) {
		t.Fatalf("rendered current hold receipt: %s, %v", raw, err)
	}
	if !strings.Contains(logs.String(), "merge_conflict_inputs_unchanged") ||
		!strings.Contains(logs.String(), "returned_current_hold") ||
		!strings.Contains(logs.String(), "receipt=true") {
		t.Fatalf("current-input receipt log missing cause/effect: %s", logs.String())
	}
}

func TestMergeConflictRefreshReplacesMovedTailAndKeepsEveryInput(t *testing.T) {
	f := newMergeResolutionFixture(t, false)
	later := f.git(f.repo, "rev-parse", "later")
	f.git(f.repo, "branch", "-D", "later")
	if _, err := f.store.RefreshMergeConflict(f.ctx, f.key, "refresh-missing", f.qualify); mergeResolutionCause(err) != "start_predecessor_ref_missing" {
		t.Fatalf("missing predecessor refreshed: %v", err)
	}
	f.git(f.repo, "branch", "later", f.run.WorktreeBase.Commit)
	old, err := f.store.ReadMergeConflict(f.ctx, f.key, f.qualify)
	if old.HoldID != f.key.HoldID || mergeResolutionCause(err) != "start_predecessor_ref_moved" {
		t.Fatalf("moved predecessor snapshot: %+v, %v", old, err)
	}
	got, err := f.store.RefreshMergeConflict(f.ctx, f.key, "refresh-moved", f.qualify)
	if err != nil || got.Next == nil || got.Next.HoldID == f.key.HoldID || got.Outcome != "next_conflict" ||
		len(got.Next.Predecessors) != len(old.Predecessors) || got.Next.Predecessors[3].Tip != f.run.WorktreeBase.Commit {
		t.Fatalf("refreshed snapshot: %+v, %v", got, err)
	}
	if _, err := f.store.ReadMergeConflict(f.ctx, f.key, f.qualify); mergeResolutionCause(err) != "merge_conflict_stale" {
		t.Fatalf("replaced hold still reads: %v", err)
	}
	r, err := f.store.copyRun(f.run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	c := r.task(f.dep.ID).MergeConflict
	if c.ID != got.Next.HoldID || !c.NotificationOwed {
		t.Fatalf("replaced hold owes no wake: %+v", c)
	}
	// The exact original tip set may recur. The original wake and hold are spent.
	f.git(f.repo, "update-ref", "refs/heads/later", later)
	again, err := f.store.RefreshMergeConflict(f.ctx, got.Next.MergeConflictKey, "refresh-returned", f.qualify)
	if err != nil || again.Next == nil || again.Next.HoldID == f.key.HoldID || again.Next.Predecessors[3].Tip != later {
		t.Fatalf("reappearing conflict reused its original hold: %+v, %v", again, err)
	}
}

func TestResolvedMergeSupersedesBeforeAdmission(t *testing.T) {
	f := newMergeResolutionFixture(t, false)
	req := f.resolution(f.key, "resolved")
	receipt, err := f.store.ResolveMergeConflict(f.ctx, req, f.qualify)
	if err != nil || receipt.Outcome != "start_ready" || receipt.HoldID != f.key.HoldID ||
		receipt.Into != req.Into || receipt.Tip != req.Tip || receipt.Commit != req.Commit {
		t.Fatalf("accepted resolution receipt: %+v, %v", receipt, err)
	}
	run, err := f.store.copyRun(f.run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	task := run.task(f.dep.ID)
	action, err := f.store.beginPreparedAdmission(f.ctx, run.RunID, task.ID, "provisional", "provisional-command")
	if err != nil {
		t.Fatal(err)
	}
	wt, err := f.store.provisionWorktree(f.ctx, run, task, 1, action)
	if err != nil || wt == nil {
		action.finish()
		t.Fatalf("provisional worktree: %+v, %v", wt, err)
	}
	// Move the ref after creation, before reservation. The new fold is
	// clean, and the later, independent tip must still be in the start.
	f.git(f.repo, "update-ref", "refs/heads/conflicting", req.Commit)
	_, _, inputErr := f.store.worktreeStart(f.ctx, run, task)
	if !replaceableMergeInputs(inputErr) {
		t.Fatalf("admission accepted old start: %v", inputErr)
	}
	err = f.store.verifyResolvedAdmissionInputs(f.ctx, run, task, wt, action)
	action.finish()
	if !errors.Is(err, errMergeSuperseded) {
		t.Fatalf("post-resolution supersession: %v", err)
	}
	if _, err := os.Stat(wt.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unused worktree cleanup unobserved: %v", err)
	}
	if err := f.store.RecoverAdmissions(f.ctx, run.RunID); err != nil {
		t.Fatalf("discarded provisional worktree stranded recovery: %v", err)
	}
	run, err = f.store.copyRun(run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	start, _, err := f.store.worktreeStart(f.ctx, run, run.task(task.ID))
	if err != nil || start == "" {
		t.Fatalf("refreshed start: %s, %v", start, err)
	}
	for _, branch := range []string{"first", "second", "conflicting", "later"} {
		f.git(f.repo, "merge-base", "--is-ancestor", branch, start)
	}
	if ids, err := f.store.readyTaskIDs(f.run.RunID); err != nil || len(ids) != 1 || ids[0] != f.dep.ID {
		t.Fatalf("clean supersession did not continue normally: %v, %v", ids, err)
	}
}
