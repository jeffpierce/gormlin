package runartifacts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/hostgit"
	"github.com/jeffpierce/gormlin/internal/tools"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func readFile(ctx context.Context, path string) ([]byte, string, error) {
	var file *os.File
	var err error
	if boundary := tools.ReadBoundaryFrom(ctx); boundary != nil {
		var verdict tools.ReadVerdict
		file, verdict, err = boundary.Open(path)
		if err != nil {
			return nil, "", err
		}
		if file == nil {
			return nil, "", tools.RefuseProjectRead(ctx, "jobs", "run_artifacts_publish", verdict)
		}
	} else {
		entry, err := os.Lstat(path)
		if err != nil {
			return nil, "", err
		}
		if !entry.Mode().IsRegular() || entry.Size() > 32<<20 {
			return nil, "", fmt.Errorf("run artifacts: file is not a bounded regular file")
		}
		file, err = os.Open(path)
		if err != nil {
			return nil, "", err
		}
	}
	defer file.Close()
	if err := tools.ConfirmLocalFile(ctx, path, file); err != nil {
		return nil, "", err
	}
	info, err := file.Stat()
	if err != nil {
		return nil, "", err
	}
	if !info.Mode().IsRegular() || info.Size() > 32<<20 {
		return nil, "", fmt.Errorf("run artifacts: file is not a bounded regular file")
	}
	data, err := io.ReadAll(io.LimitReader(file, (32<<20)+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(data)) > 32<<20 {
		return nil, "", fmt.Errorf("run artifacts: file exceeded its bound while reading")
	}
	return data, info.Mode().Perm().String(), nil
}

func git(ctx context.Context, root string, args ...string) ([]byte, error) {
	result, err := hostgit.Run(ctx, hostgit.Request{Dir: root, Env: tools.GitEnvironment(ctx, nil), Args: args})
	if err != nil {
		if result.Stderr != "" {
			err = fmt.Errorf("%w: %s", err, result.Stderr)
		}
		return nil, err
	}
	return result.Stdout, nil
}

func gitRoot(ctx context.Context, path string) (string, error) {
	output, err := git(ctx, path, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	root := strings.TrimSpace(string(output))
	if !filepath.IsAbs(root) {
		return "", fmt.Errorf("run artifacts: Git returned a non-absolute repository root")
	}
	return filepath.Clean(root), nil
}

func explicitGitChange(ctx context.Context, root, path string) (bool, error) {
	output, err := git(ctx, root, "--literal-pathspecs", "status", "--porcelain=v1", "--untracked-files=all", "--", path)
	if err != nil {
		return false, err
	}
	return len(strings.TrimSpace(string(output))) != 0, nil
}

// gitIgnores reports that path is an untracked file the repository's ignore rules hide.
func gitIgnores(ctx context.Context, root, path string) (bool, error) {
	output, err := git(ctx, root, "--literal-pathspecs", "status", "--porcelain=v1", "--ignored", "--untracked-files=all", "--", path)
	return strings.HasPrefix(string(output), "!! "), err
}

func workspacePath(root, literal string) (string, error) {
	if !filepath.IsAbs(root) || literal == "" || filepath.IsAbs(literal) || filepath.VolumeName(literal) != "" {
		return "", fmt.Errorf("run artifacts: workspace publication requires a relative path")
	}
	clean := filepath.Clean(filepath.FromSlash(literal))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("run artifacts: path escapes the selected workspace")
	}
	full := filepath.Join(root, clean)
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("run artifacts: path escapes the selected workspace")
	}
	return full, nil
}

func relativeRepoPath(root, full string) (string, error) {
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("run artifacts: file is outside its repository")
	}
	return filepath.ToSlash(rel), nil
}
