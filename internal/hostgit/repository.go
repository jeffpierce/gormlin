package hostgit

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ErrNoRepository is a folder in no git repository.
var ErrNoRepository = errors.New("not a git repository (or any of the parent directories)")

// Repository is where git keeps the parts of one checkout. WorkTree is empty
// when the folder asked about is a git folder itself.
type Repository struct {
	WorkTree  string
	GitDir    string // this checkout's own: HEAD, index
	CommonDir string // shared by all checkouts: config, refs
	objects   string
}

// Locate finds the repository dir is in by git's own rules, without running git.
func Locate(dir string) (Repository, error) {
	current, err := filepath.Abs(dir)
	if err != nil {
		return Repository{}, err
	}
	if resolved, err := filepath.EvalSymlinks(current); err == nil {
		current = resolved
	}
	first, err := os.Stat(current)
	if err != nil {
		return Repository{}, err
	}
	for {
		marker := filepath.Join(current, ".git")
		if info, err := os.Stat(marker); err == nil && !info.IsDir() {
			target, err := readPathLine(marker, current, "gitdir:")
			if err != nil {
				return Repository{}, err
			}
			return repositoryAt(target, current)
		} else if err == nil && isGitDir(marker) {
			return repositoryAt(marker, current)
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return Repository{}, err
		}
		if isGitDir(current) {
			return repositoryAt(current, "")
		}
		parent := filepath.Dir(current)
		if parent == current {
			return Repository{}, ErrNoRepository
		}
		if info, err := os.Stat(parent); err != nil || !sameDevice(first, info) {
			return Repository{}, ErrNoRepository // git stops at a mounted volume
		}
		current = parent
	}
}

func repositoryAt(gitDir, workTree string) (Repository, error) {
	if !isGitDir(gitDir) {
		return Repository{}, fmt.Errorf("%q is not a git folder", gitDir)
	}
	out := Repository{WorkTree: workTree, GitDir: gitDir, CommonDir: commonOf(gitDir)}
	out.objects = filepath.Join(out.CommonDir, "objects")
	return out, nil
}

// bound is the repository a request's own GIT_DIR names, or the one Dir is in.
func bound(request Request) (Repository, error) {
	value := func(name string) string {
		for _, entry := range request.Env {
			if found, ok := strings.CutPrefix(entry, name+"="); ok {
				return found
			}
		}
		return ""
	}
	gitDir := value("GIT_DIR")
	if gitDir == "" {
		return Locate(request.Dir)
	}
	out, err := repositoryAt(gitDir, value("GIT_WORK_TREE"))
	if common := value("GIT_COMMON_DIR"); common != "" {
		out.CommonDir = common
	}
	if objects := value("GIT_OBJECT_DIRECTORY"); objects != "" {
		out.objects = objects
	}
	return out, err
}

func commonOf(gitDir string) string {
	if common, err := readPathLine(filepath.Join(gitDir, "commondir"), gitDir, ""); err == nil {
		return common
	}
	return gitDir
}

func isGitDir(dir string) bool {
	if head, err := os.Lstat(filepath.Join(dir, "HEAD")); err != nil || head.IsDir() {
		return false
	}
	common := commonOf(dir)
	for _, name := range []string{"objects", "refs"} {
		if info, err := os.Stat(filepath.Join(common, name)); err != nil || !info.IsDir() {
			return false
		}
	}
	return true
}

// readPathLine reads one of git's one-line path files; a relative path starts at base.
func readPathLine(file, base, prefix string) (string, error) {
	raw, err := readRegular(file, 64<<10)
	if err != nil {
		return "", err
	}
	path, ok := strings.CutPrefix(strings.TrimRight(string(raw), "\r\n"), prefix)
	if path = strings.TrimSpace(path); !ok || path == "" {
		return "", fmt.Errorf("%q does not name a git folder", file)
	}
	if path = filepath.FromSlash(path); !filepath.IsAbs(path) {
		path = filepath.Join(base, path)
	}
	return filepath.Clean(path), nil
}

// readRegular reads a file whose kind the repository chose: a pipe put in its
// place is refused, not waited on.
func readRegular(path string, limit int64) ([]byte, error) {
	file, err := openNoWait(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("%q is not a regular file of at most %d bytes", path, limit)
	}
	return io.ReadAll(io.LimitReader(file, limit))
}
