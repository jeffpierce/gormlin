package exec

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// worktreeWorld runs real Project commands in scratch git repositories: main,
// its linked worktree tree, and other, a second repository with its own.
type worktreeWorld struct {
	base, main, tree, other, otherTree string
	denied                             []string
	tool                               *Tool
	mu                                 sync.Mutex
	logs                               bytes.Buffer
}

func (w *worktreeWorld) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.logs.Write(b)
}

func (w *worktreeWorld) takeLogs() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	defer w.logs.Reset()
	return w.logs.String()
}

func newWorktreeWorld(t *testing.T) *worktreeWorld {
	t.Helper()
	keys := projectSandboxKeys(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	in := func(name string) string { return filepath.Join(base, name) }
	w := &worktreeWorld{base: base, main: in("main"), tree: in("tree"), other: in("other"), otherTree: in("other-tree")}
	for _, pair := range [][2]string{{w.main, w.tree}, {w.other, w.otherTree}} {
		newRepository(t, pair[0])
		hostGit(t, pair[0], "worktree", "add", "-q", "-b", "side", pair[1])
	}
	log := slog.New(slog.NewTextHandler(w, nil))
	previous := slog.Default()
	slog.SetDefault(log)
	t.Cleanup(func() { slog.SetDefault(previous) })
	w.tool = New(Table{}, nil)
	w.tool.confiner = &sandbox.Confiner{Security: func() seam.SecurityConfig { return seam.SecurityConfig{} },
		DataRoot: in("data"), CacheRoot: in("cache"), GuardedKeys: keys, Log: log,
		ReadProjectBoundary: func(_ context.Context, root string, agent seam.OpaqueID) (*seam.ProjectReadBoundary, error) {
			return credentialpaths.ProjectBoundary(root, nil, agent, credentialpaths.Sources{DataRoot: in("data"),
				EnrolledFiles: func() ([]string, error) { return w.denied, nil }})
		}}
	return w
}

func newRepository(t *testing.T, dir string) {
	t.Helper()
	writeText(t, filepath.Join(dir, "tracked.txt"), "one\n")
	hostGit(t, dir, "init", "-q", ".")
	hostGit(t, dir, "add", "tracked.txt")
	hostGit(t, dir, "commit", "-q", "-m", "first of "+filepath.Base(dir))
}

func writeText(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

var testAuthor = []string{"-c", "user.name=Test", "-c", "user.email=test@example.test", "-c", "commit.gpgsign=false", "-c", "protocol.file.allow=always"}

func hostGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := osexec.Command("git", append(append([]string{}, testAuthor...), args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v %s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// git runs one sandboxed git command in project and returns its exit code, its
// output and the notice the agent is shown.
func (w *worktreeWorld) git(t *testing.T, project string, args ...string) (int64, string, string) {
	t.Helper()
	return w.run(t, project, "git", append(append([]string{}, testAuthor...), args...)...)
}

// reads checks whether a plain sandboxed program, which has no part in git's
// own checks, can read each file.
func (w *worktreeWorld) reads(t *testing.T, want bool, project string, paths ...string) {
	t.Helper()
	for _, path := range paths {
		command := []string{"/bin/cat", path}
		if runtime.GOOS == "windows" {
			command = []string{"cmd.exe", "/d", "/c", "type", path}
		}
		if code, _, _ := w.run(t, project, command[0], command[1:]...); (code == 0) != want {
			t.Errorf("read %s: exit %d, want allowed=%v", path, code, want)
		}
	}
}

func (w *worktreeWorld) run(t *testing.T, project, command string, args ...string) (int64, string, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	ctx = tools.WithExecutionContext(ctx, tools.ExecutionContext{PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject},
		WorkspaceRoot: project, StandingAgentID: "agent:test", OperationID: "op-1", ToolCallID: "call-1"})
	prepared, err := w.tool.Prepare(ctx, Params{Command: command, Args: args})
	if err != nil {
		t.Fatalf("prepare %s %v: %v", command, args, err)
	}
	defer prepared.Release()
	var mu sync.Mutex
	var out strings.Builder
	process, err := jobprocess.NewWithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))).Start(ctx, prepared.Spec, func(_ seam.JobOutputSource, b []byte) {
		mu.Lock()
		defer mu.Unlock()
		out.Write(b)
	})
	if err != nil {
		t.Fatalf("start %s %v: %v", command, args, err)
	}
	defer process.Close()
	exit, err := process.Wait(ctx)
	if err != nil || exit.RootExitCode == nil {
		t.Fatalf("wait %s %v: %+v %v", command, args, exit, err)
	}
	mu.Lock()
	defer mu.Unlock()
	text := strings.TrimSpace(out.String())
	t.Logf("%s: %s %s -> exit %d: %s", filepath.Base(project), command, strings.TrimPrefix(strings.Join(args, " "), strings.Join(testAuthor, " ")+" "), *exit.RootExitCode, text)
	return *exit.RootExitCode, text, sharedGitNotice(prepared.sharedGit, "", text)
}

func (w *worktreeWorld) works(t *testing.T, project, want string, args ...string) {
	t.Helper()
	if code, out, _ := w.git(t, project, args...); code != 0 || !strings.Contains(out, want) {
		t.Errorf("git %v: exit %d, want 0 and %q", args, code, want)
	}
}

func (w *worktreeWorld) fails(t *testing.T, project string, args ...string) {
	t.Helper()
	if code, _, _ := w.git(t, project, args...); code == 0 {
		t.Errorf("git %v worked, want a refusal", args)
	}
}

// history checks the three commands that must work in a linked worktree.
func (w *worktreeWorld) history(t *testing.T, project string) {
	t.Helper()
	writeText(t, filepath.Join(project, "tracked.txt"), "two\n")
	w.works(t, project, "M tracked.txt", "status", "--short")
	w.works(t, project, "first of", "log", "--oneline")
	w.works(t, project, "+two", "diff")
}

func TestProjectLinkedWorktreeReadsItsRepository(t *testing.T) {
	w := newWorktreeWorld(t)
	w.history(t, w.tree)
	common := filepath.Join(w.main, ".git")
	var receipt string
	for line := range strings.Lines(w.takeLogs()) {
		if strings.Contains(line, "sandbox Project command launched") {
			receipt = line
		}
	}
	// The handler quotes a list with a backslash in it, doubling each one.
	logged := strings.ReplaceAll(common, `\`, `\\`)
	reads, writes, found := strings.Cut(receipt, "write_roots=")
	if !found || !strings.Contains(reads, logged) || strings.Contains(writes, logged) {
		t.Errorf("start receipt does not list %s as read only: %s", common, receipt)
	}

	// Only the git folder is shared, not the files beside it.
	w.reads(t, true, w.tree, filepath.Join(common, "HEAD"))
	w.reads(t, false, w.tree, filepath.Join(w.main, "tracked.txt"), filepath.Join(w.other, ".git", "HEAD"))

	// Nothing there can be written, and the agent is told what to do.
	before := hostGit(t, w.main, "for-each-ref")
	for _, args := range [][]string{{"commit", "-a", "-m", "second"}, {"add", "tracked.txt"}, {"branch", "made"}} {
		code, out, notice := w.git(t, w.tree, args...)
		if code == 0 || !strings.Contains(notice, "Committing from a linked worktree") || !strings.Contains(notice, "needs Full mode") {
			t.Errorf("git %v: exit %d, notice %q for %q", args, code, notice, out)
		}
	}
	w.fails(t, w.tree, "config", "--file", filepath.Join(common, "config"), "core.pager", "made")
	if after := hostGit(t, w.main, "for-each-ref"); after != before {
		t.Errorf("the repository changed:\n%s\n%s", before, after)
	}

	// The main checkout and any ordinary repository commit as before.
	writeText(t, filepath.Join(w.main, "tracked.txt"), "three\n")
	w.works(t, w.main, "1 file changed", "commit", "-a", "-m", "second")
}

// The .git file is the project's own, so a command can make it say anything.
func TestProjectRewrittenGitFileWidensNothing(t *testing.T) {
	w := newWorktreeWorld(t)
	dotGit := filepath.Join(w.tree, ".git")
	original, err := os.ReadFile(dotGit)
	if err != nil {
		t.Fatal(err)
	}
	otherGit := filepath.Join(w.other, ".git")
	claim := func(name, gitdir, cause string) {
		t.Run(name, func(t *testing.T) {
			writeText(t, dotGit, "gitdir: "+filepath.ToSlash(gitdir)+"\n")
			w.takeLogs()
			w.fails(t, w.tree, "log", "--oneline")
			w.reads(t, false, w.tree, filepath.Join(otherGit, "HEAD"), filepath.Join(w.other, "tracked.txt"), filepath.Join(w.main, ".git", "HEAD"))
			if logged := w.takeLogs(); !strings.Contains(logged, "cause="+cause) {
				t.Errorf("no refusal with cause %s in %s", cause, logged)
			}
		})
	}
	claim("another repository", otherGit, "gitdir_is_not_a_linked_worktree")
	claim("another repository's worktree", filepath.Join(otherGit, "worktrees", "other-tree"), "gitdir_back_pointer_names_other_checkout")
	// A registration made up inside the project, with everything git asks for.
	forged := filepath.Join(w.tree, "worktrees", "made")
	writeText(t, filepath.Join(forged, "gitdir"), dotGit+"\n")
	writeText(t, filepath.Join(forged, "commondir"), otherGit+"\n")
	writeText(t, filepath.Join(forged, "HEAD"), "ref: refs/heads/side\n")
	claim("a registration in the project", forged, "gitdir_inside_the_project")
	writeText(t, dotGit, string(original))
	w.works(t, w.tree, "first of main", "log", "--oneline")
}
