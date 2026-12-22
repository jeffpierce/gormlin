package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/procspawn"
)

// gitSettings are the user's git settings a Project command keeps: who
// commits, and how git writes files. Every other setting is left out, because
// a git configuration can hold sign-in tokens and programs to run.
const gitSettings = `^(user\.(name|email)|init\.defaultbranch|core\.(autocrlf|eol|longpaths|symlinks|precomposeunicode)|pull\.(rebase|ff)|push\.default|merge\.conflictstyle)$`

// gitSignIn replaces the helpers that would hand git a saved sign-in, which a
// Project command cannot reach, with one that says so.
const gitSignIn = `[credential]
	helper =
	helper = "!f() { test \"$1\" = get && echo 'Gormlin: Project mode keeps your saved sign-ins from commands, so git cannot sign in here. Public repositories work. Run this in Full mode for a private one or to push.' >&2; }; f"
`

// projectEnv prepares a Project command's own settings under temp, which goes
// with the command, and returns the variables that point tools at them.
func projectEnv(temp string) ([]string, error) {
	home := filepath.Join(temp, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	config := filepath.Join(home, ".gitconfig")
	if err := os.WriteFile(config, gitConfig(temp), 0o600); err != nil {
		return nil, err
	}
	env := []string{"GIT_CONFIG_GLOBAL=" + config, "GIT_TERMINAL_PROMPT=0"}
	if runtime.GOOS != "windows" {
		return env, nil
	}
	links := filepath.Join(home, "node-links.cjs")
	if err := os.WriteFile(links, nodeLinks, 0o600); err != nil {
		return nil, err
	}
	roaming := filepath.Join(temp, "roaming")
	if err := os.MkdirAll(roaming, 0o700); err != nil {
		return nil, err
	}
	// Windows points TEMP and LOCALAPPDATA at the environment's own folder.
	return append(env, "HOME="+home, "APPDATA="+roaming, `NODE_OPTIONS=--require "`+filepath.ToSlash(links)+`"`), nil
}

// gitConfig is the kept settings as a git configuration file; without git, or
// without settings, only the sign-in notice.
func gitConfig(dir string) []byte {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := procspawn.CommandContext(ctx, "git", "config", "--global", "--includes", "--null", "--get-regexp", gitSettings)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return []byte(gitSignIn)
	}
	var b strings.Builder
	b.WriteString(gitSignIn)
	for _, entry := range strings.Split(string(out), "\x00") {
		name, value, ok := strings.Cut(entry, "\n")
		section, key, dotted := strings.Cut(name, ".")
		if !ok || !dotted {
			continue
		}
		value = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`).Replace(value)
		b.WriteString("[" + section + "]\n\t" + key + " = \"" + value + "\"\n")
	}
	return []byte(b.String())
}
