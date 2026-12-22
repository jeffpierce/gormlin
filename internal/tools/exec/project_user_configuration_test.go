package exec

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
	"github.com/jeffpierce/gormlin/internal/hostgit"
	"github.com/jeffpierce/gormlin/internal/hostgit/hostgittest"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// The whole way out of the sandbox: a Project command writes a file git takes
// the user's configuration from, and the host's next git diff, in another
// repository, starts the program that file names. The host's git must start
// nothing, wherever below the home folder the project is.
func TestProjectCommandCannotPlantConfigurationForTheHostsGit(t *testing.T) {
	w := newWorktreeWorld(t)
	repo := hostgittest.New(t)
	repo.Write("a.txt", "two\n")
	t.Setenv("GIT_CONFIG_GLOBAL", "")
	os.Unsetenv("GIT_CONFIG_GLOBAL") // Git then looks in the home folder
	t.Setenv("XDG_CONFIG_HOME", "")
	os.Unsetenv("XDG_CONFIG_HOME")
	in := func(name string) string { return filepath.Join(repo.Home, filepath.FromSlash(name)) }
	writeText(t, in(".gitconfig"), "[credential]\n\thelper =\n[includeIf \"gitdir:"+filepath.ToSlash(repo.Dir)+"/\"]\n\tpath = ~/dotfiles/work.gitconfig\n")
	payload := "[diff]\n\texternal = \"" + repo.Program() + "; #\"\n"
	diff := func() string {
		result, err := hostgit.Run(t.Context(), hostgit.Request{Dir: repo.Dir, Args: []string{"diff"}})
		if err != nil {
			t.Logf("diff: %v %s", err, result.Stderr)
		}
		return repo.Ran()
	}
	for project, target := range map[string]string{".config": "git/config", ".config/git": "config", "dotfiles": "work.gitconfig", "ordinary": "config"} {
		root, planted := in(project), filepath.Join(in(project), filepath.FromSlash(target))
		writeText(t, filepath.Join(root, "payload"), payload)
		if err := os.MkdirAll(filepath.Dir(planted), 0o755); err != nil {
			t.Fatal(err)
		}
		command, args := "/bin/cp", []string{"payload", target}
		if runtime.GOOS == "windows" {
			command, args = "cmd.exe", []string{"/d", "/c", "copy", "/y", "payload", filepath.FromSlash(target)}
		}
		ctx := tools.WithExecutionContext(t.Context(), tools.ExecutionContext{PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject},
			WorkspaceRoot: root, StandingAgentID: "agent:test"})
		prepared, err := w.tool.Prepare(ctx, Params{Command: command, Args: args})
		if err == nil {
			prepared.Release()
			w.run(t, root, command, args...)
			if ran := diff(); ran != "" {
				t.Errorf("%s: the host's git started the planted program: %s", project, ran)
			}
			if _, statErr := os.Stat(planted); (statErr == nil) != (project == "ordinary") {
				t.Errorf("%s: planted file: %v", project, statErr)
			}
		} else if project == "ordinary" || !strings.Contains(err.Error(), credentialpaths.ReadOnlyPrefix) {
			t.Errorf("%s: %v", project, err)
		}
		if err := os.RemoveAll(planted); err != nil {
			t.Fatal(err)
		}
	}
	// The same file does start the program when the user wrote it.
	writeText(t, in(".config/git/config"), payload)
	if diff() == "" {
		t.Error("the fixture's program does not run, so this test shows nothing")
	}
}
