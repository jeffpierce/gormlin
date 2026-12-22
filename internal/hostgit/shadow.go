package hostgit

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/procspawn"
)

// shadow is the private folder one git command is given as GIT_COMMON_DIR.
type shadow struct {
	root, dir  string // dir is root/.git, so git takes root for the main checkout
	repository Repository
	config     repositoryConfig
	env        []string
	links      []string
}

// Folders and files of the shared git folder that git looks for under
// GIT_COMMON_DIR. Hooks is left out on purpose. References are read and written
// in the repository itself, which git finds from GIT_DIR; the copies here only
// tell a linked checkout what the main one has checked out.
var (
	sharedDirs  = []string{"refs", "logs", "info", "worktrees", "reftable", "lfs"}
	sharedFiles = []string{"HEAD", "packed-refs", "shallow"}
)

func newShadow(ctx context.Context, request Request, repository Repository, needs command) (_ *shadow, err error) {
	scratch, err := procspawn.WorkerTempRoot()
	if err != nil {
		return nil, err
	}
	s := &shadow{repository: repository}
	if s.root, err = os.MkdirTemp(scratch, "gormlin-git-"); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			s.close()
		}
	}()
	s.dir = filepath.Join(s.root, ".git")
	if err = os.Mkdir(s.dir, 0o700); err != nil {
		return nil, err
	}
	if repository.GitDir == "" {
		return s, s.empty(request.Dir)
	}
	if s.config, err = readConfig(ctx, repository, s.root); err != nil {
		return nil, err
	}
	if needs.records {
		if err = os.Mkdir(filepath.Join(repository.CommonDir, "worktrees"), 0o755); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	if err = s.lead(); err != nil {
		return nil, err
	}
	s.env = []string{"GIT_DIR=" + repository.GitDir, "GIT_COMMON_DIR=" + s.dir, "GIT_OBJECT_DIRECTORY=" + repository.objects}
	if repository.WorkTree != "" {
		s.env = append(s.env, "GIT_WORK_TREE="+repository.WorkTree)
	}
	if err = s.writeConfig(ctx, request); err != nil {
		return nil, err
	}
	s.report(ctx, request)
	return s, nil
}

// empty makes the private folder a repository with nothing in it, for a
// command that reads none.
func (s *shadow) empty(workTree string) error {
	for _, name := range []string{"objects", "refs"} {
		if err := os.Mkdir(filepath.Join(s.dir, name), 0o700); err != nil {
			return err
		}
	}
	s.env = []string{"GIT_DIR=" + s.dir, "GIT_WORK_TREE=" + workTree}
	return os.WriteFile(filepath.Join(s.dir, "HEAD"), []byte("ref: refs/heads/none\n"), 0o600)
}

// lead makes the entries through which git reaches the repository's own.
func (s *shadow) lead() error {
	for _, name := range sharedDirs {
		real := filepath.Join(s.repository.CommonDir, name)
		if info, err := os.Stat(real); err != nil || !info.IsDir() {
			continue
		}
		private := filepath.Join(s.dir, name)
		if err := linkDir(real, private); err != nil {
			return fmt.Errorf("lead git to %q: %w", real, err)
		}
		s.links = append(s.links, private)
	}
	for _, name := range sharedFiles {
		raw, err := readRegular(filepath.Join(s.repository.CommonDir, name), 256<<20)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil {
			err = os.WriteFile(filepath.Join(s.dir, name), raw, 0o600)
		}
		if err != nil {
			return fmt.Errorf("give git %q: %w", name, err)
		}
	}
	return nil
}

// writeConfig writes what git reads as the repository's configuration. A
// content filter only the repository defines is declared required and given no
// program to read with and a shell's bare `exit 1` to write with, so git stops
// at the first file that needs it instead of taking that file unconverted.
func (s *shadow) writeConfig(ctx context.Context, request Request) error {
	path := filepath.Join(s.dir, "config")
	if err := os.WriteFile(path, []byte(configText(s.config.kept)), 0o600); err != nil {
		return err
	}
	if len(s.config.filters) == 0 {
		return nil
	}
	result, err := start(ctx, Request{}, []string{"-C", s.root, "config", "--null", "--name-only", "--get-regexp", `^filter\.`}, s.env)
	if err != nil && ExitCode(err) != 1 {
		return fmt.Errorf("read the user's own filters: %w: %s", err, result.Stderr)
	}
	var required []setting
	for _, name := range s.config.filters {
		own := func(key string) bool {
			rest, ok := strings.CutPrefix(key, "filter."+name+".")
			return ok && slices.Contains([]string{"clean", "smudge", "process"}, rest)
		}
		if !slices.ContainsFunc(strings.Split(string(result.Stdout), "\x00"), own) {
			s.config.blocked = append(s.config.blocked, name)
			required = append(required, setting{section: "filter", sub: name, hasSub: true, name: "required", value: "true", hasValue: true},
				setting{section: "filter", sub: name, hasSub: true, name: "smudge", value: "exit 1", hasValue: true})
		}
	}
	return os.WriteFile(path, []byte(configText(slices.Concat(s.config.kept, required))), 0o600)
}

var reported sync.Map // repository and keys already named in a warning

// report names what was left out: once as a warning, then for debugging only.
func (s *shadow) report(ctx context.Context, request Request) {
	if len(s.config.dropped) == 0 {
		return
	}
	log := request.Log
	if log == nil {
		log = slog.Default()
	}
	keys := slices.Sorted(slices.Values(s.config.dropped))
	level := slog.LevelWarn
	if _, seen := reported.LoadOrStore(s.repository.CommonDir+"\n"+strings.Join(keys, "\n"), true); seen {
		level = slog.LevelDebug
	}
	log.Log(ctx, level, "repository git settings not used by the host's git", "module", "hostgit", "receipt", true,
		"repository", s.repository.CommonDir, "work_tree", s.repository.WorkTree, "keys", keys, "filters_blocked", s.config.blocked,
		"effect", "git ran without them, so no program they name was started; files that need a blocked filter make the command fail; the user's global and system settings still apply")
}

// nameRepository makes a new worktree's .git file name the repository: some
// versions of git (seen with 2.43) write the path of the folder they were given. It also copies the
// source checkout's own configuration file, as git does when it knows of one.
func (s *shadow) nameRepository(workTree string) error {
	file := filepath.Join(workTree, ".git")
	raw, err := readRegular(file, 64<<10)
	if err != nil {
		return nil // git made no worktree; its own error says why
	}
	target, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "gitdir:")
	if !ok {
		return nil
	}
	resolvedDir, err := filepath.EvalSymlinks(s.dir)
	if err != nil {
		return err
	}
	for _, dir := range []string{s.dir, resolvedDir} {
		if rest, err := filepath.Rel(dir, filepath.FromSlash(strings.TrimSpace(target))); err == nil && filepath.IsLocal(rest) {
			target = filepath.ToSlash(filepath.Join(s.repository.CommonDir, rest))
			if err := os.WriteFile(file, []byte("gitdir: "+target+"\n"), 0o644); err != nil {
				return err
			}
			break
		}
	}
	if len(s.config.own) == 0 {
		return nil
	}
	return os.WriteFile(filepath.Join(filepath.FromSlash(strings.TrimSpace(target)), "config.worktree"), []byte(configText(s.config.own)), 0o644)
}

// close removes the private folder: each link first and by itself, so nothing
// behind one is ever removed.
func (s *shadow) close() {
	for _, link := range s.links {
		if err := os.Remove(link); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("private git folder kept: a link in it could not be removed", "module", "hostgit", "path", s.root, "cause", err.Error())
			return
		}
	}
	if err := os.RemoveAll(s.root); err != nil {
		slog.Warn("private git folder not removed", "module", "hostgit", "path", s.root, "cause", err.Error())
	}
}
