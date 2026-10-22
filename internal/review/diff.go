package review

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type DiffLine = seam.ReviewDiffLine
type FileDiff = seam.ReviewFileDiff

// UnifiedDiff reads only the immutable captured images, never live files.
// Metadata (file identity/mode/existence) stays in the enclosing manifest.
func UnifiedDiff(ctx context.Context, file FileChange) (FileDiff, error) {
	out := FileDiff{Path: file.Path, Lines: []DiffLine{}}
	for _, image := range []FileImage{file.Before, file.After} {
		if len(image.Content) > MaxFileBytes {
			return out, errors.New("review: diff content exceeds bound")
		}
		if image.Exists && digest(image.Content) != image.SHA256 {
			return out, errors.New("review: captured file digest mismatch")
		}
		if bytes.ContainsRune(image.Content, 0) || !utf8.Valid(image.Content) {
			out.Binary = true
		}
	}
	if out.Binary {
		return out, nil
	}
	dir, err := os.MkdirTemp("", "gormlin-review-diff-")
	if err != nil {
		return out, err
	}
	defer os.RemoveAll(dir)
	for name, content := range map[string][]byte{"before": file.Before.Content, "after": file.After.Content} {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0600); err != nil {
			return out, err
		}
	}
	raw, err := gitOutput(ctx, dir, MaxFileBytes*3, "diff", "--no-index", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "--diff-algorithm=myers", "--no-indent-heuristic", "--unified=3", "--", "before", "after")
	var exit *exec.ExitError
	if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 1) {
		return out, err
	}
	return parseUnified(out, string(raw))
}

var hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@`)

func parseUnified(out FileDiff, raw string) (FileDiff, error) {
	oldLine, newLine := 0, 0
	inHunk := false
	for _, line := range strings.Split(strings.TrimSuffix(raw, "\n"), "\n") {
		if match := hunkHeader.FindStringSubmatch(line); match != nil {
			var err error
			oldLine, err = strconv.Atoi(match[1])
			if err != nil {
				return out, err
			}
			newLine, err = strconv.Atoi(match[2])
			if err != nil {
				return out, err
			}
			inHunk = true
			out.Lines = append(out.Lines, DiffLine{Kind: "hunk", Text: line})
			continue
		}
		if !inHunk {
			continue
		}
		old, next := oldLine, newLine
		row := DiffLine{}
		switch {
		case strings.HasPrefix(line, " "):
			row = DiffLine{Kind: "context", Text: line[1:], OldLine: &old, NewLine: &next}
			oldLine++
			newLine++
		case strings.HasPrefix(line, "+"):
			row = DiffLine{Kind: "added", Text: line[1:], NewLine: &next}
			out.Added++
			newLine++
		case strings.HasPrefix(line, "-"):
			row = DiffLine{Kind: "removed", Text: line[1:], OldLine: &old}
			out.Removed++
			oldLine++
		case strings.HasPrefix(line, "\\ "):
			row = DiffLine{Kind: "note", Text: line[2:]}
		default:
			return out, fmt.Errorf("review: unexpected unified diff line")
		}
		out.Lines = append(out.Lines, row)
	}
	return out, nil
}
