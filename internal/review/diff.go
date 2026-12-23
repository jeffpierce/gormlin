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
	"slices"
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
	files := []FileChange{file}
	err := unifiedDiffs(ctx, files)
	return files[0].Diff, err
}

// diffFlags are the one way Gormlin compares files: git's own unified diff,
// with nothing a repository or the person's settings could change.
var diffFlags = []string{"--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "--diff-algorithm=myers", "--no-indent-heuristic", "--unified=3"}

// unifiedDiffs sets the diff of every file. Git compares two folders holding
// all the before and after images, so it is started once per batch of files.
func unifiedDiffs(ctx context.Context, files []FileChange) error {
	dir, err := os.MkdirTemp("", "gormlin-review-diff-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	batch, held := 0, 0
	run := func() error {
		if held == 0 {
			return nil
		}
		folder := filepath.Join(dir, strconv.Itoa(batch))
		raw, err := gitOutput(ctx, folder, 0, slices.Concat([]string{"diff", "--no-index"}, diffFlags, []string{"--", "before", "after"})...)
		var exit *exec.ExitError
		if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 1) {
			return err
		}
		for section := range strings.SplitSeq("\n"+string(raw), "\ndiff --git a/before/") {
			number, _, _ := strings.Cut(section, " ")
			i, err := strconv.Atoi(number)
			if err != nil {
				continue // what comes before the first file
			}
			if files[i].Diff, err = parseUnified(files[i].Diff, section); err != nil {
				return err
			}
		}
		batch, held = batch+1, 0
		return os.RemoveAll(folder)
	}
	for i := range files {
		file := &files[i]
		file.Diff = FileDiff{Path: file.Path, Lines: []DiffLine{}}
		for _, image := range []FileImage{file.Before, file.After} {
			if image.Size > 0 {
				file.Diff.TooLarge = true
				continue
			}
			if image.Exists && digest(image.Content) != image.SHA256 {
				return errors.New("review: captured file digest mismatch")
			}
			if bytes.ContainsRune(image.Content, 0) || !utf8.Valid(image.Content) {
				file.Diff.Binary = true
			}
		}
		if file.Diff.Binary || file.Diff.TooLarge {
			continue
		}
		for name, content := range map[string][]byte{"before": file.Before.Content, "after": file.After.Content} {
			side := filepath.Join(dir, strconv.Itoa(batch), name)
			if err := os.MkdirAll(side, 0700); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(side, strconv.Itoa(i)), content, 0600); err != nil {
				return err
			}
		}
		if held += 1 + len(file.Before.Content) + len(file.After.Content); held >= gitBatchBytes {
			if err := run(); err != nil {
				return err
			}
		}
	}
	return run()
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
		if strings.HasPrefix(line, "diff --git ") { // a header; a row never starts like this
			inHunk = false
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
