package sandbox

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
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

// projectEnv prepares a Project command's own settings under its temp folder,
// which goes with the command, and returns the variables that point tools at
// them.
func projectEnv(l launchSpec) ([]string, error) {
	temp := l.temp
	home := filepath.Join(temp, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	config := filepath.Join(home, ".gitconfig")
	if err := os.WriteFile(config, gitConfig(temp), 0o600); err != nil {
		return nil, err
	}
	env := append(rustEnv(l.cache), "GIT_CONFIG_GLOBAL="+config, "GIT_TERMINAL_PROMPT=0")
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
	config, _ := readGitConfig(dir)
	return config
}

// readGitConfig is gitConfig with the reason git's settings could not be read.
func readGitConfig(dir string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := procspawn.CommandContext(ctx, "git", "config", "--global", "--includes", "--null", "--get-regexp", gitSettings)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.Is(err, exec.ErrNotFound) || errors.As(err, &exit) && exit.ExitCode() == 1 {
			err = nil // no git, or none of these settings
		}
		return []byte(gitSignIn), err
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
	return []byte(b.String()), nil
}

// noUserGitFiles stops git from looking in the user's home folder for the
// ignore and attributes files it reads when no setting names them.
const noUserGitFiles = "[core]\n\texcludesFile =\n\tattributesFile =\n"

// NativeGitConfig keeps the same settings in one file for the commands a
// native provider runs in its own Project sandbox, which cannot read the
// user's own git configuration either, and returns its path. The path stays
// the same, so a provider session that is already open sees a changed setting.
// The folder must not be writable in any sandbox. An error comes with the path
// of an earlier file when there is one.
func NativeGitConfig(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "project.gitconfig")
	saved, savedErr := os.ReadFile(path)
	config, err := readGitConfig(dir)
	config = append(config, noUserGitFiles...)
	if savedErr == nil && (err != nil || bytes.Equal(saved, config)) {
		return path, err
	}
	temp, writeErr := os.CreateTemp(dir, "project-*.tmp")
	if writeErr == nil {
		defer os.Remove(temp.Name())
		_, writeErr = temp.Write(config)
		writeErr = errors.Join(writeErr, temp.Close())
	}
	if writeErr == nil {
		writeErr = os.Rename(temp.Name(), path)
	}
	if writeErr != nil {
		if savedErr != nil {
			path = ""
		}
		return path, writeErr
	}
	return path, err
}
