package dag

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type mergeResolutionFixture struct {
	offerFixture // reuses the local Git command helper
	dep          *taskDoc
	key          MergeConflictKey
	qualify      MergeConflictQualifier
}

func newMergeResolutionFixture(t *testing.T, chained bool) *mergeResolutionFixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	log := slog.New(slog.DiscardHandler)
	h, err := homestest.Open(t, t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	f := &mergeResolutionFixture{offerFixture: offerFixture{t: t, ctx: context.Background(), repo: t.TempDir(), store: &Store{homes: h, log: log}}}
	git := func(args ...string) string { return f.git(f.repo, args...) }
	write := func(file, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(f.repo, file), []byte(value+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		git("add", "--", file)
		git("commit", "-qm", value)
	}
	git("init", "-qb", "main")
	git("config", "core.autocrlf", "false")
	write("clash.txt", "base")
	base := gitworktree.Base{Repo: f.repo, Ref: "refs/heads/main", Commit: git("rev-parse", "HEAD")}
	f.dep = &taskDoc{ID: "dependent", Key: "dependent", State: "ready"}
	parent := seam.ConversationCoordinate{ConversationID: "owner-conversation", StandingAgentID: "owner-agent", HeadID: "owner-head", Generation: 7}
	f.run = &runDoc{RunID: "run", Principal: "owner", Parent: parent, GoalID: "goal", GoalRevision: 3, State: "running",
		CreatedAt: now(), WorktreeBase: &base, Tasks: []*taskDoc{f.dep}, Isolation: "worktree",
		Workspace: &seam.DAGRunWorkspace{Selection: seam.AcceptedWorkspace{Path: f.repo}}}
	expectedOwner := MergeConflictOwner{Principal: "owner", Parent: parent, GoalID: "goal", GoalRevision: 3}
	f.qualify = func(_ context.Context, owner MergeConflictOwner) error {
		if owner != expectedOwner {
			return errors.New("unexpected orchestrator coordinate")
		}
		return nil
	}
	makeTip := func(name, file string) {
		t.Helper()
		git("switch", "-qc", name, base.Commit)
		write(file, name)
		id := seam.OpaqueID(name)
		p := &taskDoc{ID: id, Key: name, State: "completed", Current: "attempt-" + id}
		p.Attempts = []*attemptDoc{{ID: p.Current, State: "completed", Worktree: &worktreeDoc{Branch: name}}}
		f.run.Tasks = append(f.run.Tasks, p)
		f.run.Edges = append(f.run.Edges, edgeDoc{Parent: id, Child: f.dep.ID})
	}
	makeTip("first", "clash.txt")
	makeTip("second", "second.txt")
	makeTip("conflicting", "clash.txt")
	makeTip("later", "later.txt")
	if chained {
		makeTip("conflicting-again", "clash.txt")
	}
	git("switch", "-q", "main")
	if err := f.store.insert(f.run); err != nil {
		t.Fatal(err)
	}
	_, _, err = f.store.worktreeStart(f.ctx, f.run, f.dep)
	var conflict *mergeConflictRefusal
	if !errors.As(err, &conflict) || conflict.record.ConflictIndex != 2 {
		t.Fatalf("expected conflict after synthetic prefix: %v", err)
	}
	if err := f.store.retainMergeConflict(f.ctx, f.run.RunID, f.dep.ID, conflict); err != nil {
		t.Fatal(err)
	}
	f.key = MergeConflictKey{RunID: f.run.RunID, TaskID: f.dep.ID, HoldID: conflict.record.ID}
	return f
}

func (f *mergeResolutionFixture) resolution(key MergeConflictKey, branch string) MergeResolution {
	f.t.Helper()
	s, err := f.store.ReadMergeConflict(f.ctx, key, f.qualify)
	if err != nil {
		f.t.Fatal(err)
	}
	tree := f.git(f.repo, "rev-parse", s.Pair.Into+"^{tree}")
	commit := f.git(f.repo, "commit-tree", tree, "-p", s.Pair.Into, "-p", s.Pair.Tip, "-m", branch)
	f.git(f.repo, "branch", branch, commit)
	return MergeResolution{MergeConflictKey: key, Into: s.Pair.Into, Tip: s.Pair.Tip, Commit: commit, OperationID: seam.OpaqueID(branch)}
}

func TestMergeResolutionReplaysAfterGCAndAdmitsExactTail(t *testing.T) {
	f := newMergeResolutionFixture(t, true)
	saved, err := f.store.copyRun(f.run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	pair := saved.task(f.dep.ID).MergeConflict
	if ids, err := f.store.readyTaskIDs(f.run.RunID); err != nil || len(ids) != 0 {
		t.Fatalf("unresolved hold was eligible for admission: %v, %v", ids, err)
	}
	f.git(f.repo, "gc", "--quiet", "--prune=now")
	if out, err := exec.Command("git", "-C", f.repo, "cat-file", "-e", pair.Into).CombinedOutput(); err == nil {
		t.Fatalf("synthetic commit %s survived GC: %s", pair.Into, out)
	}
	req := f.resolution(f.key, "resolution-one")
	if req.Into != pair.Into || req.Tip != pair.Tip {
		t.Fatalf("reconstruction changed the pair: %+v, want %s %s", req, pair.Into, pair.Tip)
	}
	deny := errors.New("caller is not the orchestrator")
	if _, err := f.store.ResolveMergeConflict(f.ctx, req, func(context.Context, MergeConflictOwner) error { return deny }); !errors.Is(err, deny) {
		t.Fatalf("unqualified resolution: %v", err)
	}
	badPair := req
	badPair.Into = req.Tip
	if _, err := f.store.ResolveMergeConflict(f.ctx, badPair, f.qualify); mergeResolutionCause(err) != "merge_conflict_pair_mismatch" {
		t.Fatalf("wrong pair: %v", err)
	}
	badCommit := req
	badCommit.Commit = req.Into
	if _, err := f.store.ResolveMergeConflict(f.ctx, badCommit, f.qualify); mergeResolutionCause(err) != "start_resolution_ancestry" {
		t.Fatalf("one-parent resolution: %v", err)
	}
	later := f.git(f.repo, "rev-parse", "later")
	f.git(f.repo, "update-ref", "refs/heads/later", f.run.WorktreeBase.Commit)
	if _, err := f.store.ResolveMergeConflict(f.ctx, req, f.qualify); mergeResolutionCause(err) != "start_predecessor_ref_moved" {
		t.Fatalf("moved tail: %v", err)
	}
	f.git(f.repo, "update-ref", "refs/heads/later", later)

	first, err := f.store.ResolveMergeConflict(f.ctx, req, f.qualify)
	if err != nil || first.NextHoldID == "" || first.NextHoldID == req.HoldID || first.Start != "" {
		t.Fatalf("expected next hold: %+v, %v", first, err)
	}
	if _, err := f.store.ResolveMergeConflict(f.ctx, req, f.qualify); mergeResolutionCause(err) != "merge_conflict_stale" {
		t.Fatalf("spent hold: %v", err)
	}
	f.git(f.repo, "gc", "--quiet", "--prune=now")
	nextKey := f.key
	nextKey.HoldID = first.NextHoldID
	second := f.resolution(nextKey, "resolution-two")
	last, err := f.store.ResolveMergeConflict(f.ctx, second, f.qualify)
	if err != nil || last.Start != second.Commit || last.NextHoldID != "" {
		t.Fatalf("expected final start: %+v, %v", last, err)
	}
	if ids, err := f.store.readyTaskIDs(f.run.RunID); err != nil || len(ids) != 1 || ids[0] != f.dep.ID {
		t.Fatalf("accepted hold was not eligible for first admission: %v, %v", ids, err)
	}
	saved, err = f.store.copyRun(f.run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	task := saved.task(f.dep.ID)
	start, parents, err := f.store.worktreeStart(f.ctx, saved, task)
	if err != nil || start != last.Start || len(parents) != 5 || parents[3].Tip != later {
		t.Fatalf("first admission start %s, parents=%+v: %v", start, parents, err)
	}
	for _, p := range parents {
		f.git(f.repo, "merge-base", "--is-ancestor", p.Tip, start)
	}
	if files := f.git(f.repo, "ls-tree", "--name-only", start); !strings.Contains(files, "later.txt") || !strings.Contains(files, "second.txt") {
		t.Fatalf("resolved start lost a folded tree change: %s", files)
	}
	wt, err := f.store.provisionWorktree(f.ctx, saved, task, 1)
	if err != nil || wt == nil || wt.StartCommit != last.Start {
		t.Fatalf("first worktree: %+v, %v", wt, err)
	}
	if head := f.git(wt.Path, "rev-parse", "HEAD"); head != last.Start {
		t.Fatalf("first worktree HEAD %s, want %s", head, last.Start)
	}
	f.git(f.repo, "update-ref", "refs/heads/later", f.run.WorktreeBase.Commit)
	if _, _, err := f.store.worktreeStart(f.ctx, saved, task); mergeResolutionCause(err) != "start_predecessor_ref_moved" {
		t.Fatalf("first admission from a stale ref: %v", err)
	}
}

func TestStopSettlesRunDuringMergeResolution(t *testing.T) {
	f := newMergeResolutionFixture(t, false)
	req := f.resolution(f.key, "resolution")
	ctx, cancel := context.WithTimeout(f.ctx, 10*time.Second)
	defer cancel()
	entered, proceed := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := f.store.ResolveMergeConflict(ctx, req, func(ctx context.Context, owner MergeConflictOwner) error {
			close(entered)
			select {
			case <-proceed:
				return f.qualify(ctx, owner)
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		done <- err
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("resolution ended before qualification: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	stopped := make(chan error, 1)
	go func() {
		_, err := f.store.stopRun(ctx, seam.DAGTaskCommand{RunID: f.key.RunID, CommandID: "stop"})
		stopped <- err
	}()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("Stop waited behind merge resolution admission")
	}
	close(proceed)
	select {
	case err := <-done:
		if mergeResolutionCause(err) != "run_stop_requested" {
			t.Fatalf("late resolution did not observe Stop: %v", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	run, err := f.store.copyRun(f.run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if task := run.task(f.dep.ID); !run.StopRequested || task.State != "cancelled" || task.MergeConflict != nil || task.Current != "" {
		t.Fatalf("late resolution reopened the stopped run: %+v", task)
	}
}
