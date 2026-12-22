package review

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/procspawn"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/tools"
)

type boundedOutput struct {
	bytes.Buffer
	limit    int
	exceeded bool
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		b.exceeded = true
		return 0, errors.New("review: git output exceeds bound")
	}
	return b.Buffer.Write(p)
}
func gitBytes(ctx context.Context, root string, args ...string) ([]byte, error) {
	return gitOutput(ctx, root, MaxFileBytes, args...)
}
func gitOutput(ctx context.Context, root string, limit int, args ...string) ([]byte, error) {
	return gitInvocation(ctx, root, limit, "", nil, args...)
}
func gitInvocation(ctx context.Context, root string, limit int, index string, input []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	argv := append([]string{"--literal-pathspecs", "-C", root}, args...)
	cmd := procspawn.CommandContext(ctx, "git", argv...)
	hideProcess(cmd)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "GIT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = tools.GitEnvironment(ctx, append(cmd.Env, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0"))
	if index != "" {
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+index)
	}
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	out, stderr := &boundedOutput{limit: limit}, &boundedOutput{limit: 4096}
	cmd.Stdout, cmd.Stderr = out, stderr
	runErr := cmd.Run()
	if out.exceeded || stderr.exceeded {
		return nil, errors.New("review: git output exceeds bound; complete result unavailable")
	}
	if err := runErr; err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return out.Bytes(), fmt.Errorf("review: git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out.Bytes(), nil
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
