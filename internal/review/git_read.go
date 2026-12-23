package review

import (
	"context"
	"errors"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/hostgit"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/tools"
)

func gitBytes(ctx context.Context, root string, args ...string) ([]byte, error) {
	return gitOutput(ctx, root, MaxFileBytes, args...)
}
func gitOutput(ctx context.Context, root string, limit int, args ...string) ([]byte, error) {
	return gitInvocation(ctx, root, limit, "", nil, args...)
}
func gitInvocation(ctx context.Context, root string, limit int, index string, input []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	env := append(tools.GitEnvironment(ctx, nil), "GIT_OPTIONAL_LOCKS=0")
	if index != "" {
		env = append(env, "GIT_INDEX_FILE="+index)
	}
	result, err := hostgit.Run(ctx, hostgit.Request{Dir: root, Env: env, Stdin: input, Limit: limit,
		Args: append([]string{"--literal-pathspecs"}, args...)})
	if errors.Is(err, hostgit.ErrOutputLimit) {
		return nil, errors.New("review: git output exceeds bound; complete result unavailable")
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return result.Stdout, fmt.Errorf("review: git %s: %w: %s", args[0], err, result.Stderr)
	}
	return result.Stdout, nil
}
func gitText(ctx context.Context, root string, args ...string) (string, error) {
	data, err := gitBytes(ctx, root, args...)
	return strings.TrimSpace(string(data)), err
}
func repositoryRoot(ctx context.Context, supplied string) (string, error) {
	if !filepath.IsAbs(supplied) {
		return "", errors.New("review: repository must be an absolute host-qualified path")
	}
	root, err := filepath.EvalSymlinks(filepath.Clean(supplied))
	if err != nil {
		return "", err
	}
	actual, err := gitText(ctx, root, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	actual, err = filepath.EvalSymlinks(filepath.FromSlash(actual))
	if err != nil {
		return "", err
	}
	if pathIdentity(root) != pathIdentity(actual) {
		return "", errors.New("review: supplied directory is not the repository root")
	}
	return root, nil
}
func pathIdentity(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}
func literalPath(root, path string) (string, error) {
	if path == "" || filepath.IsAbs(path) || strings.ContainsAny(path, "\\\x00:") {
		return "", fmt.Errorf("review: invalid literal path %q", path)
	}
	for _, part := range strings.Split(path, "/") {
		if part == "" || part == "." || part == ".." || strings.EqualFold(part, ".git") || strings.TrimRight(part, ". ") != part {
			return "", fmt.Errorf("review: invalid path component in %q", path)
		}
	}
	// Resolve existing ancestors, including junctions, without following a final
	// symlink: a symlink's proposed bytes are its link target, not target content.
	parent := filepath.Dir(filepath.Join(root, filepath.FromSlash(path)))
	for {
		resolved, err := filepath.EvalSymlinks(parent)
		if err == nil {
			rel, err := filepath.Rel(root, resolved)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return "", errors.New("review: path ancestor escapes repository")
			}
			break
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		next := filepath.Dir(parent)
		if next == parent {
			return "", err
		}
		parent = next
	}
	return path, nil
}
func committedImage(ctx context.Context, root, commit, path string) (FileImage, error) {
	data, err := gitBytes(ctx, root, "ls-tree", "-z", commit, "--", path)
	if err != nil {
		return FileImage{}, err
	}
	if len(data) == 0 {
		return FileImage{}, nil
	}
	header, actualPath, ok := strings.Cut(strings.TrimSuffix(string(data), "\x00"), "\t")
	fields := strings.Fields(header)
	if !ok || actualPath != path || len(fields) != 3 || fields[1] != "blob" {
		return FileImage{}, errors.New("review: manifest path is not an exact file blob")
	}
	content, err := gitBytes(ctx, root, "cat-file", "blob", fields[2])
	if err != nil {
		return FileImage{}, err
	}
	return FileImage{Exists: true, Mode: fields[0], SHA256: digest(content), Content: content}, nil
}
func workingImage(root, path string) (FileImage, error) {
	return workingImageContext(context.Background(), root, path)
}

func workingImageContext(ctx context.Context, root, path string) (FileImage, error) {
	if _, err := literalPath(root, path); err != nil {
		return FileImage{}, err
	}
	absolute := filepath.Join(root, filepath.FromSlash(path))
	if err := tools.CheckLocalRead(ctx, absolute); err != nil {
		return FileImage{}, err
	}
	info, err := os.Lstat(absolute)
	if os.IsNotExist(err) {
		return FileImage{}, nil
	}
	if err != nil {
		return FileImage{}, err
	}
	mode := "100644"
	var content []byte
	if info.Mode()&os.ModeSymlink != 0 {
		mode = "120000"
		target, err := os.Readlink(absolute)
		if err != nil {
			return FileImage{}, err
		}
		if err := tools.CheckLocalRead(ctx, absolute); err != nil {
			return FileImage{}, err
		}
		content = []byte(target)
	} else {
		if !info.Mode().IsRegular() {
			return FileImage{}, errors.New("review: manifest entry is not a regular file or symlink")
		}
		if info.Size() > MaxFileBytes {
			return FileImage{}, errors.New("review: proposed file exceeds content bound")
		}
		if info.Mode().Perm()&0111 != 0 {
			mode = "100755"
		}
		var file *os.File
		if boundary := tools.ReadBoundaryFrom(ctx); boundary != nil {
			var verdict tools.ReadVerdict
			file, verdict, err = boundary.Open(absolute)
			if err != nil {
				return FileImage{}, err
			}
			if file == nil {
				return FileImage{}, tools.RefuseProjectRead(ctx, "review", "review_publish", verdict)
			}
		} else {
			file, err = os.Open(absolute)
			if err != nil {
				return FileImage{}, err
			}
		}
		if err := tools.ConfirmLocalFile(ctx, absolute, file); err != nil {
			_ = file.Close()
			return FileImage{}, err
		}
		content, err = io.ReadAll(io.LimitReader(file, MaxFileBytes+1))
		closeErr := file.Close()
		if err != nil {
			return FileImage{}, err
		}
		if closeErr != nil {
			return FileImage{}, closeErr
		}
		if len(content) > MaxFileBytes {
			return FileImage{}, errors.New("review: file grew beyond content bound")
		}
	}
	return FileImage{Exists: true, Mode: mode, SHA256: digest(content), Content: content}, nil
}
