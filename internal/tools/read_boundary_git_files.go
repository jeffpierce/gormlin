package tools

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// readGitPath reads one of Git's one-line path files; a relative path starts
// at base.
func readGitPath(file, base, prefix string) (string, error) {
	raw, err := readLocalFile(file)
	if err != nil {
		return "", err
	}
	path, ok := strings.CutPrefix(strings.TrimRight(raw, "\r\n"), prefix)
	if !ok || path == "" {
		return "", fmt.Errorf("%s does not name a Git folder", quoted(file))
	}
	if path = filepath.FromSlash(path); !filepath.IsAbs(path) {
		path = filepath.Join(base, path)
	}
	return path, nil
}

func readLocalFile(path string) (string, error) {
	const limit = 64 << 10
	file, err := localFS.open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err == nil && len(raw) > limit {
		err = fmt.Errorf("%s is too large", quoted(path))
	}
	return string(raw), err
}

func listDir(folder *os.File, err error) ([]fs.DirEntry, error) {
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	return folder.ReadDir(-1)
}
