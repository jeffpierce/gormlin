package dag

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// perRunGate answers the review release gate per run; runs it does not name are released.
type perRunGate map[seam.OpaqueID]bool

func (g perRunGate) CanCleanupWorktree(_ context.Context, run, _, _, _ seam.OpaqueID, _ string) (bool, error) {
	if released, named := g[run]; named {
		return released, nil
	}
	return true, nil
}

// writeNestedRun stores a run that a worker started inside parent's checkout:
// its workspace and recorded git base are that checkout.
func writeNestedRun(t *testing.T, f *cleanupFixture, id seam.OpaqueID, state string) {
	t.Helper()
	// The base is discovered the way provisioning discovers it, so it records the
	// repository's common git directory.
	base, found, err := gitworktree.Inspect(context.Background(), slog.Default(), f.worktree.Path)
	if err != nil || !found {
		t.Fatalf("inspect nested base: found=%v err=%v", found, err)
	}
	writeNestedRunBase(t, f, id, state, base)
}

// writeNestedRunBase is writeNestedRun with an explicit recorded base.
func writeNestedRunBase(t *testing.T, f *cleanupFixture, id seam.OpaqueID, state string, base gitworktree.Base) {
	t.Helper()
	run := nestedRunDoc(f, id, state, base)
	body, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	jobState := jobfiles.StateDone
	if state == "running" {
		jobState = jobfiles.StateRunning
	}
	if err = f.homes.Jobs.Write(jobfiles.Job{ID: string(id), Kind: kindDAG, State: jobState, CreatedAt: time.Now().UTC(), Body: body}); err != nil {
		t.Fatal(err)
	}
}

// insertNestedRun saves the nested run through the store, as run creation does,
// for a run that appears while the host is already running.
func insertNestedRun(t *testing.T, f *cleanupFixture, id seam.OpaqueID, state string) {
	t.Helper()
	base, found, err := gitworktree.Inspect(context.Background(), slog.Default(), f.worktree.Path)
	if err != nil || !found {
		t.Fatalf("inspect nested base: found=%v err=%v", found, err)
	}
	if err = f.store.insert(nestedRunDoc(f, id, state, base)); err != nil {
		t.Fatal(err)
	}
}

func nestedRunDoc(f *cleanupFixture, id seam.OpaqueID, state string, base gitworktree.Base) *runDoc {
	return &runDoc{RunID: id, State: state, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Isolation: "worktree", WorktreeBase: &base,
		Workspace: &seam.DAGRunWorkspace{Selection: seam.AcceptedWorkspace{Path: f.worktree.Path, Source: "operation", ConversationID: "conversation"}},
		Tasks:     []*taskDoc{{ID: "ntask", Key: "ntask", State: state, Current: "nattempt", Attempts: []*attemptDoc{{ID: "nattempt", State: state}}}}}
}

// Blocker 1: a checkout that is the workspace and git base of a nested run is
// kept while that run is live or has an unreleased proposal, and released once
// the nested run is terminal and released.
func TestSweepKeepsCheckoutUsedByNestedRun(t *testing.T) {
	cases := []struct {
		name       string
		nested     string
		gate       perRunGate
		wantRemain bool
		wantCause  string
	}{
		{"running nested run", "running", nil, true, "nested_run_not_terminal"},
		{"terminal nested run with unreleased proposal", "completed", perRunGate{"nested-run": false}, true, "nested_run_proposal_unreleased"},
		{"terminal released nested run", "completed", perRunGate{"nested-run": true}, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newCleanupFixture(t, "parent-run", "failed", "active")
			gate := perRunGate{"parent-run": true}
			for k, v := range tc.gate {
				gate[k] = v
			}
			f.store.SetWorktreeCleanupReview(gate)
			writeNestedRun(t, f, "nested-run", tc.nested)
			if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
				t.Fatal(err)
			}
			if f.hasPath() != tc.wantRemain {
				t.Fatalf("checkout remains=%v want %v; logs=%s", f.hasPath(), tc.wantRemain, f.logText.String())
			}
			if tc.wantCause != "" && !strings.Contains(f.logText.String(), "cause="+tc.wantCause) {
				t.Fatalf("keep was not explained with cause %s: %s", tc.wantCause, f.logText.String())
			}
		})
	}
}

// Blocker 3: a checkout with uncommitted work keeps every byte of it, including
// untracked files under out/, and is recorded as retained.
func TestDirtyCheckoutKeepsUntrackedOutFiles(t *testing.T) {
	f := newCleanupFixture(t, "dirty-out-run", "failed", "active")
	if err := os.MkdirAll(filepath.Join(f.worktree.Path, "out"), 0o700); err != nil {
		t.Fatal(err)
	}
	precious := filepath.Join(f.worktree.Path, "out", "notes.txt")
	cleanupWrite(t, precious, "hand-written, uncommitted\n")
	cleanupWrite(t, filepath.Join(f.worktree.Path, "base.txt"), "edited\n")
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(precious); err != nil || string(got) != "hand-written, uncommitted\n" {
		t.Fatalf("uncommitted out/ file was changed: %q err=%v", got, err)
	}
	run, err := f.store.copyRun("dirty-out-run")
	if err != nil {
		t.Fatal(err)
	}
	record := run.task("task1").Attempts[0].Worktree
	if record.State != "retained_dirty" || record.Cleanup == nil || record.Cleanup.UncommittedPaths != 2 {
		t.Fatalf("dirty checkout not recorded with both paths: %+v cleanup=%+v", record, record.Cleanup)
	}
}

// Blocker 3: ignored build output is not dirt; git removes it with the checkout.
func TestIgnoredOutputRemovedWithCleanCheckout(t *testing.T) {
	f := newCleanupFixture(t, "ignored-out-run", "completed", "active")
	cleanupWrite(t, filepath.Join(f.worktree.Path, ".gitignore"), "/out/\n")
	cleanupGit(t, f.worktree.Path, "add", "--", ".gitignore")
	cleanupGit(t, f.worktree.Path, "-c", "user.name=worker", "-c", "user.email=worker@example.invalid", "commit", "--quiet", "-m", "ignore out")
	if err := os.MkdirAll(filepath.Join(f.worktree.Path, "out"), 0o700); err != nil {
		t.Fatal(err)
	}
	cleanupWrite(t, filepath.Join(f.worktree.Path, "out", "gormlin.exe"), "build output")
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.hasPath() {
		t.Fatalf("clean checkout with only ignored output remains: %s", f.logText.String())
	}
}

// Blocker 3: the registration row matches path and branch, but the folder's
// own .git points at the primary repository, so nothing in it is touched.
func TestFolderWhoseGitPointerIsNotItsRegistrationIsUntouched(t *testing.T) {
	f := newCleanupFixture(t, "pointer-run", "failed", "active")
	untracked := filepath.Join(f.worktree.Path, "out", "keep.txt")
	if err := os.MkdirAll(filepath.Dir(untracked), 0o700); err != nil {
		t.Fatal(err)
	}
	cleanupWrite(t, untracked, "keep")
	cleanupWrite(t, filepath.Join(f.worktree.Path, ".git"), "gitdir: "+filepath.ToSlash(filepath.Join(f.repo, ".git"))+"\n")
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(untracked); err != nil || !f.hasPath() {
		t.Fatalf("folder with a foreign .git pointer was touched: %v", err)
	}
	if !strings.Contains(f.logText.String(), "cause=git_pointer_mismatch:gitdir_outside_repository_worktrees") {
		t.Fatalf("keep was not explained: %s", f.logText.String())
	}
	run, err := f.store.copyRun("pointer-run")
	if err != nil {
		t.Fatal(err)
	}
	if state := run.task("task1").Attempts[0].Worktree.State; state != "active" {
		t.Fatalf("worktree state changed to %q", state)
	}
}

// Blocker 4: every status and removal step runs while the fence for exactly this
// checkout is held, retries included, and the fence is gone afterwards.
func TestRemovalAndRetriesRunUnderTheCommandFence(t *testing.T) {
	f := newCleanupFixture(t, "fenced-run", "failed", "active")
	fences := &cleanupFences{}
	f.store.SetCommandJobActivityReader(cleanupActivityReader{fences: fences})
	var heldAtTry []int
	f.store.removeWorktree = func(ctx context.Context, log *slog.Logger, repo, path string) error {
		heldAtTry = append(heldAtTry, fences.heldNow())
		if len(heldAtTry) == 1 {
			return os.ErrPermission
		}
		return gitworktree.Remove(ctx, log, repo, path)
	}
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.hasPath() || len(heldAtTry) != 2 || heldAtTry[0] != 1 || heldAtTry[1] != 1 {
		t.Fatalf("removal not fenced across its retries: held=%v exists=%v logs=%s", heldAtTry, f.hasPath(), f.logText.String())
	}
	if fences.heldNow() != 0 || len(fences.acquired) != 1 || !samePathForTest(fences.acquired[0], f.worktree.Path) {
		t.Fatalf("fence leaked or wrong path: held=%d acquired=%v", fences.heldNow(), fences.acquired)
	}
}

// Blocker 4: a command admitted before the fence is visible in the fence's own
// snapshot (a plain read reports nothing), and keeps the checkout.
func TestCommandAdmittedBeforeFenceKeepsCheckout(t *testing.T) {
	f := newCleanupFixture(t, "admitted-run", "failed", "active")
	fences := &cleanupFences{}
	f.store.SetCommandJobActivityReader(cleanupActivityReader{fences: fences, jobs: []seam.CommandJobActivity{{WorkingDirectory: filepath.Join(f.worktree.Path, "Sub")}}})
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !f.hasPath() || !strings.Contains(f.logText.String(), "cause=active_command_job_uses_worktree") {
		t.Fatalf("checkout with a command admitted before the fence was removed: exists=%v logs=%s", f.hasPath(), f.logText.String())
	}
	if fences.heldNow() != 0 {
		t.Fatal("fence leaked")
	}
}
func TestSweepKeepsCheckoutWhenCommandAdmissionCannotBeFenced(t *testing.T) {
	f := newCleanupFixture(t, "unfenced-run", "failed", "active")
	f.store.SetCommandJobActivityReader(plainActivityReader{})
	if err := f.store.SweepTerminalWorktrees(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !f.hasPath() || !strings.Contains(f.logText.String(), "cause=command_job_fence_unavailable") {
		t.Fatalf("unfenced admission still allowed removal: exists=%v logs=%s", f.hasPath(), f.logText.String())
	}
}

type plainActivityReader struct{}

func (plainActivityReader) ReadActiveCommandJobs(context.Context) (seam.CommandJobActivitySnapshot, error) {
	return seam.CommandJobActivitySnapshot{Available: true}, nil
}

func samePathForTest(a, b string) bool {
	return gitworktree.PathWithin(a, b) && gitworktree.PathWithin(b, a)
}
