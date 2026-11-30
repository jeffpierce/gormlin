package dag

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// gormlin_bugs:103: a dependent's worktree contains its predecessor's commit,
// a dependent that adds nothing offers no duplicate changeset, and one that
// adds work offers everything its branch would merge.
func TestDependentWorktreeStartsFromPredecessor(t *testing.T) {
	f := newOfferFixture(t)
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	f.store.homes = h
	f.run.Workspace = &seam.DAGRunWorkspace{Selection: seam.AcceptedWorkspace{Path: f.repo}}
	f.write("core.txt", "core\n")
	f.git(f.attempt.Worktree.Path, "add", "core.txt")
	f.git(f.attempt.Worktree.Path, "commit", "--quiet", "-m", "core")
	coreTip := f.git(f.attempt.Worktree.Path, "rev-parse", "HEAD")
	f.task.Attempts = []*attemptDoc{f.attempt}
	f.run.Tasks = []*taskDoc{f.task}
	dependent := func(key string) (*taskDoc, *attemptDoc) {
		t.Helper()
		child := &taskDoc{ID: seam.OpaqueID("task-" + key), Key: key, Spec: f.task.Spec, Current: seam.OpaqueID("att-" + key)}
		f.run.Tasks = append(f.run.Tasks, child)
		f.run.Edges = append(f.run.Edges, edgeDoc{Parent: f.task.ID, Child: child.ID})
		wt, err := f.store.provisionWorktree(f.ctx, f.run, child, 1)
		if err != nil {
			t.Fatal(err)
		}
		if wt.StartCommit != coreTip || f.git(wt.Path, "rev-parse", "HEAD") != coreTip {
			t.Fatalf("%s started at %s, want the predecessor tip %s", key, wt.StartCommit, coreTip)
		}
		if _, err := os.Stat(filepath.Join(wt.Path, "core.txt")); err != nil {
			t.Fatalf("%s worktree lacks the predecessor's file: %v", key, err)
		}
		a := &attemptDoc{ID: child.Current, State: "completed", Admission: f.attempt.Admission, Worktree: wt}
		child.Attempts = []*attemptDoc{a}
		return child, a
	}
	reader, ra := dependent("reads")
	if state, proposal, cause := f.store.offerOne(f.ctx, f.run, reader, ra); state != "empty" || proposal != "" || cause != nil {
		t.Fatalf("inherited-only dependent: state=%s proposal=%q cause=%v", state, proposal, cause)
	}
	if out := f.git(f.repo, "branch", "--list", ra.Worktree.Branch); out != "" {
		t.Fatalf("inherited-only dependent branch kept: %q", out)
	}
	writer, wa := dependent("place")
	if err := os.WriteFile(filepath.Join(wa.Worktree.Path, "place.txt"), []byte("place\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	state, proposal, cause := f.store.offerOne(f.ctx, f.run, writer, wa)
	if state != "offered" || cause != nil {
		t.Fatalf("dependent with work: state=%s cause=%v", state, cause)
	}
	if paths := strings.Join(f.proposalPaths(proposal), ","); paths != "core.txt,place.txt" {
		t.Fatalf("dependent changeset %s, want core.txt,place.txt (against the run base)", paths)
	}
}
