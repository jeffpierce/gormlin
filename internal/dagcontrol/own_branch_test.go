package dagcontrol_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *turnRig) gitOf(id seam.OpaqueID, key string) func(line string) string {
	path := r.task(id, key).Attempts[0].Worktree.Path
	return func(line string) string {
		r.t.Helper()
		out, err := exec.Command("git", append([]string{"-C", path, "-c", "user.name=w", "-c", "user.email=w@example.invalid"}, strings.Fields(line)...)...).CombinedOutput()
		if err != nil {
			r.t.Fatalf("git %s: %v: %s", line, err, out)
		}
		return strings.TrimSpace(string(out))
	}
}

func TestFinishingOffTheHostBranchIsRefused(t *testing.T) {
	for name, c := range map[string]struct{ leave, head, at string }{
		"other branch":    {leave: "switch -q -c fix/#1", at: "branch fix/#1."},
		"detached":        {leave: "switch -q --detach", at: "no branch (detached HEAD at "},
		"unreadable HEAD": {at: "an unknown branch (HEAD is unreadable)"},
		"malformed HEAD":  {head: "ref: refs/heads/a..b\n", at: "an unknown branch (HEAD names a malformed ref)"},
	} {
		t.Run(name, func(t *testing.T) {
			left, back := make(chan struct{}), make(chan struct{})
			r := openTurnRig(t, filepath.Join(t.TempDir(), "data"), map[string][]reply{"use": {{wait: make(chan struct{})}},
				"play": {{wait: left, calls: []seam.ToolCall{complete("Built it.")}}, {wait: back, calls: []seam.ToolCall{complete("Built it.")}}}}, inRepository(t), fullAccess)
			id := r.submit(seam.DAGTaskSpec{Key: "play"}, seam.DAGTaskSpec{Key: "use", DependsOn: []string{"play"}})
			r.until("the worker's turn", func() bool { return len(r.provider.seen("play")) == 1 })
			git, w := r.gitOf(id, "play"), r.task(id, "play").Attempts[0].Worktree
			file := filepath.Join(git("rev-parse --absolute-git-dir"), "HEAD")
			on, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case c.leave != "":
				git(c.leave)
			case c.head != "":
				err = os.WriteFile(file, []byte(c.head), 0o600)
			default:
				err = os.Remove(file)
			}
			if err != nil {
				t.Fatal(err)
			}
			close(left)
			r.until("the refusal", func() bool { return r.provider.took("play", 2) })
			wantInOrder(t, r.provider.added["play"], "The task is not finished. The worktree is on "+c.at, "Only the host's branch "+w.Branch+" counts.", "make the same call again", "task_hold")
			if err = os.WriteFile(file, on, 0o600); err != nil {
				t.Fatal(err)
			}
			git("commit -q --allow-empty -m work")
			close(back)
			r.until("the dependent", func() bool { return len(r.provider.seen("use")) == 1 })
			r.gitOf(id, "use")("merge-base --is-ancestor " + git("rev-parse "+w.Branch) + " HEAD")
		})
	}
}

func TestAVerdictOffTheHostBranchIsRefused(t *testing.T) {
	left, back := make(chan struct{}), make(chan struct{})
	accept := []seam.ToolCall{verdict("accept", "Good.")}
	r := openTurnRig(t, filepath.Join(t.TempDir(), "data"), map[string][]reply{"play": {{calls: []seam.ToolCall{complete("Built it.")}}, {text: "Done."}},
		"check": {{wait: left, calls: accept}, {wait: back, calls: accept}}}, inRepository(t), fullAccess)
	id := r.submit(seam.DAGTaskSpec{Key: "play"}, seam.DAGTaskSpec{Key: "check", DependsOn: []string{"play"}, Reviews: "play"})
	r.until("the reviewer's turn", func() bool { return len(r.provider.seen("check")) == 1 })
	git, host := r.gitOf(id, "check"), r.task(id, "check").Attempts[0].Worktree.Branch
	git("switch -q -c fix/own")
	close(left)
	r.until("the refusal", func() bool { return r.provider.took("check", 2) })
	wantInOrder(t, r.provider.added["check"], "The task is not finished. The worktree is on branch fix/own.", host)
	git("switch -q " + host)
	close(back)
	r.untilState(id, "check", "completed")
}

// The HEAD file of a repository with reftable refs is a stub that names no branch.
func TestATaskFinishesInAReftableRepository(t *testing.T) {
	dir, _ := repository(t)
	if out, err := exec.Command("git", "-C", dir, "refs", "migrate", "--ref-format=reftable").CombinedOutput(); err != nil {
		t.Skipf("this git has no reftable: %s", out)
	}
	r := openTurnRig(t, filepath.Join(t.TempDir(), "data"), map[string][]reply{"play": {{calls: []seam.ToolCall{complete("Built it.")}}, {text: "Done."}}}, inFolder(dir), fullAccess)
	r.untilState(r.submit(seam.DAGTaskSpec{Key: "play"}), "play", "completed")
	if lines := r.logged("DAG worker report refused"); len(lines) != 0 {
		t.Error(lines)
	}
}
