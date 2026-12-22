package credentialpaths

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/hostgit/hostgittest"
)

// Projects below a scratch home folder that hold, or lie in, a place a program
// of the host reads. No program but git is started.
func TestProjectReadOnlyWhereHostProgramsAreConfigured(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "home")
	in := func(name string) string { return filepath.Join(home, filepath.FromSlash(name)) }
	makeDirs(t, home)
	hostgittest.Isolate(t, home)
	t.Setenv("GIT_CONFIG_GLOBAL", "")
	os.Unsetenv("GIT_CONFIG_GLOBAL") // Git then looks in the home folder
	for name, value := range map[string]string{"XDG_CONFIG_HOME": "", "XDG_DATA_HOME": "", "XDG_CACHE_HOME": "", "CODEX_HOME": in("moved/codex"),
		"APPDATA": in("AppData/Roaming"), "LOCALAPPDATA": in("AppData/Local"), "NODE_PATH": in("work/nodepath/lib"), "PYTHONPATH": "", "npm_config_cache": in("work/npmcache")} {
		t.Setenv(name, value)
	}
	previous := documentsFolder
	documentsFolder = func() string { return in("OneDrive/Documents") }
	t.Cleanup(func() { documentsFolder = previous })
	sources := Sources{ProgramDir: filepath.Join(base, "program"), DataRoot: filepath.Join(base, "data"), CodexHome: in("configured/codex")}

	readOnly := map[string]string{ // project: a part of the message
		".config": "", ".config/git": "Git configuration", "dotfiles": "Git configuration", "for-work": "Git configuration includes",
		"githooks": "hooks folder", "githooks/more": "hooks folder", "lists": "Git attributes file", "convert": "names in a command",
		"links": "npm's settings", "work/npmcache": "npx run", ".npm": "npx run", ".npm/_npx": "npx run", "prefix": "npm",
		"AppData/Roaming/npm": "npm", "AppData/Local/npm-cache": "npx run", ".node_modules": "Node.js", "node_modules/some": "Node.js", "work/nodepath": "Node.js",
		".volta": "version manager reads", ".local/share": "", ".local/lib": "Python", ".local/lib/python3.12/site-packages": "Python", "AppData/Roaming/Python": "Python",
		".cache/uv": "uv", ".config/uv": "uv", "OneDrive/Documents": "PowerShell", "OneDrive/Documents/PowerShell/Modules/Mine": "PowerShell", ".config/powershell": "PowerShell",
		".config/fish": "your shell", "shellfiles": "your shell", ".codex": "Codex", ".codex/skills/mine": "Codex", "moved": "Codex", "configured/codex": "Codex", ".agents/skills": "Codex",
		".claude": "Claude Code", ".claude/plugins": "Claude Code", ".config/Code/User": "your editor", ".vscode/extensions": "your editor", "AppData/Local/nvim": "your editor",
		".local/share/applications": "file opener", ".config/containers": "Podman", ".config/sqlite3": "sqlite3",
	}
	ordinary := []string{"work/app", "Documents/app", "OneDrive/Documents/app", ".config/npm", ".config/other", ".local/src/app", "AppData/Local/Temp/app", "dotfiles-old",
		".codex/worktrees/1/app", "trusted", "lists/inside"}
	for name := range readOnly {
		makeDirs(t, in(name))
	}
	for _, name := range ordinary {
		makeDirs(t, in(name))
	}
	for name, body := range map[string]string{
		".gitconfig":         "[include]\n\tpath = ~/dotfiles/gitconfig\n[safe]\n\tdirectory = " + filepath.ToSlash(in("trusted")) + "\n",
		"dotfiles/gitconfig": "[includeIf \"gitdir:~/work/\"]\n\tpath = ../for-work/gitconfig\n[core]\n\thooksPath = ~/githooks\n\tattributesFile = ~/lists/attributes\n",
		"for-work/gitconfig": "[diff \"x\"]\n\ttextconv = sh ~/convert/x.sh\n",
		"links/npmrc":        "prefix=${HOME}/prefix\n",
		"shellfiles/bashrc":  "",
	} {
		if err := os.WriteFile(in(name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{".npmrc": "links/npmrc", ".bashrc": "shellfiles/bashrc"} {
		if err := os.Symlink(in(target), in(link)); err != nil {
			if runtime.GOOS != "windows" {
				t.Fatal(err)
			}
			t.Logf("no file links here: %v", err)
			delete(readOnly, filepath.Dir(target))
			delete(readOnly, "prefix")
		}
	}
	for name, part := range readOnly {
		why := ProjectReadOnly(in(name), sources)
		if why == nil {
			t.Errorf("%s: a command may write there", name)
			continue
		}
		for _, want := range []string{in(name), part, "reads when it runs outside the sandbox", "Choose repository", "Full access"} {
			if why.Class != ReadOnlyUserConfig || !strings.Contains(why.Message, want) {
				t.Errorf("%s: %s: the message lacks %q: %s", name, why.Class, want, why.Message)
			}
		}
	}
	for _, name := range ordinary {
		if why := ProjectReadOnly(in(name), sources); why != nil {
			t.Errorf("%s: %s", name, why.Message)
		}
	}

	// A link on the way to a place can be replaced where it lies.
	makeDirs(t, in("way"), in("end/git"))
	linkTo(t, in("end/git"), in("way/git"))
	if err := os.RemoveAll(in(".config/git")); err != nil {
		t.Fatal(err)
	}
	linkTo(t, in("way/git"), in(".config/git"))
	for _, name := range []string{"way", "end"} {
		if why := ProjectReadOnly(in(name), sources); why == nil {
			t.Errorf("%s: git's folder leads through it and a command may write there", name)
		}
	}

	// Without an answer from git no project is known to be safe.
	if err := os.WriteFile(in(".gitconfig"), []byte("[broken\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if why := ProjectReadOnly(in("work/app"), sources); why == nil || why.Class != ReadOnlyGitUnknown || !strings.Contains(why.Message, ".gitconfig") || !strings.Contains(why.Message, "correct that Git configuration") {
		t.Errorf("a broken Git configuration: %+v", why)
	}
}
