package exec

import (
	"context"
	"errors"
	"log/slog"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// A command that writes a file, in a scratch program folder, inside and above
// it, in a scratch home folder, and through links to them. An ordinary project
// below that home folder still works.
func TestProjectCommandsStayOutOfFoldersTheHostRunsFrom(t *testing.T) {
	keys := projectSandboxKeys(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	in := func(parts ...string) string { return filepath.Join(append([]string{base}, parts...)...) }
	home, program, app := in("people", "home"), in("programs", "Gormlin"), in("people", "home", "work", "app")
	for _, dir := range []string{app, filepath.Join(program, "cef")} {
		writeText(t, filepath.Join(dir, "file.txt"), "fixture\n")
	}
	for link, target := range map[string]string{"to-program": program, "to-home": home, "to-app": app} {
		if runtime.GOOS != "windows" {
			err = os.Symlink(target, in(link))
		} else {
			err = osexec.Command("cmd", "/c", "mklink", "/J", in(link), target).Run()
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	w := &worktreeWorld{base: base}
	log := slog.New(slog.NewTextHandler(w, nil))
	previous := slog.Default()
	slog.SetDefault(log)
	t.Cleanup(func() { slog.SetDefault(previous) })
	w.tool = New(Table{}, nil)
	w.tool.confiner = &sandbox.Confiner{Security: func() seam.SecurityConfig { return seam.SecurityConfig{} },
		DataRoot: in("data"), CacheRoot: in("cache"), GuardedKeys: keys, Log: log,
		ReadProjectBoundary: func(_ context.Context, root string, agent seam.OpaqueID) (*seam.ProjectReadBoundary, error) {
			return credentialpaths.ProjectBoundary(root, nil, agent, credentialpaths.Sources{DataRoot: in("data"), ProgramDir: program})
		}}
	command, args := "/bin/sh", []string{"-c", "echo made > made.txt"}
	if runtime.GOOS == "windows" {
		command, args = "cmd.exe", []string{"/d", "/c", "echo made> made.txt"}
	}
	for _, root := range []string{program, filepath.Join(program, "cef"), in("programs"), in("to-program"), home, in("people"), in("to-home")} {
		ctx := tools.WithExecutionContext(t.Context(), tools.ExecutionContext{PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject},
			WorkspaceRoot: root, StandingAgentID: "agent:test"})
		w.takeLogs()
		prepared, err := w.tool.Prepare(ctx, Params{Command: command, Args: args})
		var typed seam.TypedError
		if errors.As(err, &typed) && strings.HasPrefix(typed.Message, credentialpaths.ReadOnlyPrefix) && strings.HasPrefix(typed.UnderlyingCause.Type, "project_read_only_") {
			if logged := w.takeLogs(); !strings.Contains(logged, "sandbox Project command refused") || !strings.Contains(logged, "cause_type=project_read_only_") {
				t.Errorf("%s: no refusal receipt in %s", root, logged)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: refused for another reason: %v", root, err)
			continue
		}
		prepared.Release()
		code, _, _ := w.run(t, root, command, args...)
		_, made := os.Stat(filepath.Join(root, "made.txt"))
		t.Errorf("%s: the command ran (exit %d, file made: %v)", root, code, made == nil)
	}
	for _, root := range []string{app, in("to-app")} {
		if code, out, _ := w.run(t, root, command, args...); code != 0 {
			t.Errorf("%s: exit %d %s", root, code, out)
		}
		if err := os.Remove(filepath.Join(app, "made.txt")); err != nil {
			t.Error(err)
		}
	}
	// A boundary that says so is refused by the sandbox itself too.
	_, err = w.tool.confiner.Confine(sandbox.Policy{AgentID: "agent:test", Workspace: app,
		Project: &seam.ProjectReadBoundary{Root: app, ReadOnly: &seam.ProjectReadOnly{Message: "fixture reason"}}}, sandbox.Request{Executable: command, Args: args})
	if err == nil || !strings.Contains(err.Error(), "fixture reason") {
		t.Errorf("the sandbox started a command in a read-only project: %v", err)
	}
}
