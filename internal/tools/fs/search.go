package fs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const maxSearchFileBytes = 5 * 1024 * 1024

// binarySniffBytes is the portable NUL-byte head sniff used to avoid treating
// archives and executables as giant text lines. It is read BEFORE the rest of
// the file so a SQLite/cache blob costs 8 KiB, not its whole size.
const binarySniffBytes = 8 * 1024
const maxMatchTextBytes = 400
const truncMarker = "[...]"

// Search budgets. A read-only search must never hang a turn (gormlin_bugs:65:
// a walk of the data root ran 15+ minutes until the operator cancelled it).
// 60 s matches the order of exec's foreground default and is far above a
// normal repo search (seconds); 50k opened files covers a large monorepo but
// not a cache tree; 256 MiB read bounds work on a slow disk independently of
// file count. Hitting any of them returns the partial matches with
// complete:false and the reason in "stopped". They are vars so tests can lower
// them.
var (
	searchDeadline       = 60 * time.Second
	searchMaxFiles       = 50_000
	searchMaxBytes int64 = 256 * 1024 * 1024
)

// Search is grep-like: pattern is a regular expression and every hit carries
// its file, one-based line number, and bounded line text. Omission receipts
// are attached to successful results, including binary and oversized skips.
func Search(ctx context.Context, params map[string]interface{}) (tools.ToolResult, error) {
	pattern, err := requiredString(params, "pattern", "fs.search")
	if err != nil {
		return tools.ToolResult{}, err
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return tools.ToolResult{}, fmt.Errorf("fs.search: pattern %q is not a valid regular expression: %w", pattern, err)
	}
	dir := resolveDirectory(ctx, optionalString(params, "directory", ""))
	glob := optionalString(params, "glob", "")
	limit, err := optionalInt(params, "limit", 50, "fs.search")
	if err != nil {
		return tools.ToolResult{}, err
	}
	includeIgnored, err := optionalBool(params, "include_ignored", false)
	if err != nil {
		return tools.ToolResult{}, err
	}
	if glob != "" {
		if _, err := matchGlob(glob, ""); err != nil {
			return tools.ToolResult{}, err
		}
	}

	type match struct {
		File string `json:"file"`
		Line int    `json:"line"`
		Text string `json:"text"`
	}
	var matches []match
	var omissions Omissions
	var bytesRead int64
	started := time.Now()
	parent := ctx
	ctx, cancel := context.WithTimeout(parent, searchDeadline)
	defer cancel()
	if _, err := boundedReadPath(parent, "search", dir); err != nil {
		return tools.ToolResult{}, err
	}
	boundary := tools.ReadBoundaryFrom(parent)
	var linksOutside int
	var firstOutside tools.ReadVerdict
	ignorer := newIgnoreState(dir)
	slog.DebugContext(ctx, "fs.search starting", "module", fsModule, "pattern", pattern, "directory", dir, "glob", glob,
		"include_ignored", includeIgnored, "deadline", searchDeadline, "max_files", searchMaxFiles, "max_bytes", searchMaxBytes)
	walkErr := filepath.WalkDir(dir, func(filePath string, entry os.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			omissions.Skipped("unreadable", filePath)
			return nil
		}
		if entry.IsDir() {
			if !includeIgnored && ignorer.Ignored(filePath, true) {
				omissions.Skipped("ignored", filePath)
				return filepath.SkipDir
			}
			return nil
		}
		if !includeIgnored && ignorer.Ignored(filePath, false) {
			omissions.Skipped("ignored", filePath)
			return nil
		}
		if glob != "" {
			relPath, relErr := filepath.Rel(dir, filePath)
			if relErr != nil {
				omissions.Skipped("unreadable", filePath)
				return nil
			}
			ok, matchErr := matchGlob(glob, relPath)
			if matchErr != nil {
				return matchErr
			}
			if !ok {
				return nil
			}
		}
		if limit > 0 && len(matches) >= limit {
			omissions.Truncated, omissions.Limit = true, limit
			return filepath.SkipAll
		}
		if omissions.Examined >= searchMaxFiles {
			omissions.Stopped = "files_budget"
			return filepath.SkipAll
		}
		if bytesRead >= searchMaxBytes {
			omissions.Stopped = "bytes_budget"
			return filepath.SkipAll
		}
		if boundary != nil && entry.Type() != 0 {
			// A link (or junction) in the folder is read only if it leads
			// somewhere the boundary allows.
			if verdict := boundary.Check(filePath); !verdict.Allowed {
				if linksOutside == 0 {
					firstOutside = verdict
				}
				linksOutside++
				slog.DebugContext(parent, "fs.search skipped a link outside the read boundary", append([]any{"module", fsModule, "path", filePath}, verdict.Attrs()...)...)
				omissions.Skipped("denied", filePath)
				return nil
			}
		}
		info, statErr := os.Stat(filePath)
		if statErr != nil {
			omissions.Skipped("unreadable", filePath)
			return nil
		}
		if info.Size() > maxSearchFileBytes {
			// This is the 46 MB-log incident path: record it or a zero result
			// manufactures a false absence.
			omissions.Skipped("too_large", filePath)
			return nil
		}
		data, binary, n, readErr := readSearchFile(filePath)
		bytesRead += n
		if readErr != nil {
			omissions.Skipped("unreadable", filePath)
			return nil
		}
		omissions.Examined++
		if binary {
			omissions.Skipped("binary", filePath)
			return nil
		}
		for lineNumber, line := range strings.Split(string(data), "\n") {
			if lineNumber&0xfff == 0xfff && ctx.Err() != nil {
				return ctx.Err()
			}
			indices := re.FindStringIndex(line)
			if indices == nil {
				continue
			}
			matches = append(matches, match{File: filePath, Line: lineNumber + 1, Text: truncateAroundMatch(line, indices)})
			if limit > 0 && len(matches) >= limit {
				omissions.Truncated, omissions.Limit = true, limit
				return filepath.SkipAll
			}
		}
		return nil
	})
	if walkErr != nil {
		if ctx.Err() == nil {
			return tools.ToolResult{}, fmt.Errorf("fs.search: walk %q: %w", dir, walkErr)
		}
		// Deadline or cancel: keep what was found. Dropping it is what made the
		// 15-minute hang yield nothing at all.
		omissions.Stopped = "deadline"
		if parent.Err() != nil && !errors.Is(parent.Err(), context.DeadlineExceeded) {
			omissions.Stopped = "cancelled"
		}
	}
	if linksOutside > 0 {
		slog.InfoContext(parent, "fs.search skipped links outside the read boundary", append([]any{"module", fsModule,
			"directory", dir, "links_skipped", linksOutside}, firstOutside.Attrs()...)...)
	}
	result := map[string]interface{}{"pattern": pattern, "count": len(matches), "matches": matches}
	omissions.Report(result)
	if notice := ignoredNotice(&omissions, true, len(matches)); notice != "" {
		result["notice"] = notice
	}
	if linksOutside > 0 {
		notice := fmt.Sprintf("%d link(s) lead outside the project folder and the folders the operator added, or into a credential location; project mode did not read them (counted as denied).", linksOutside)
		if previous, ok := result["notice"].(string); ok && previous != "" {
			notice = previous + " " + notice
		}
		result["notice"] = notice
	}
	if omissions.Stopped != "" {
		result["bytes_read"] = bytesRead
		slog.WarnContext(parent, "fs.search stopped early; returning partial results", "module", fsModule, "reason", omissions.Stopped,
			"directory", dir, "count", len(matches), "examined", omissions.Examined, "bytes_read", bytesRead,
			"elapsed_ms", time.Since(started).Milliseconds(), "deadline", searchDeadline, "max_files", searchMaxFiles, "max_bytes", searchMaxBytes)
	}
	slog.InfoContext(parent, "fs.search complete", "module", fsModule, "count", len(matches), "examined", omissions.Examined, "complete", omissions.Complete(),
		"stopped", omissions.Stopped, "ignored", omissions.Ignored, "include_ignored", includeIgnored, "elapsed_ms", time.Since(started).Milliseconds())
	return marshalResult(result)
}

// readSearchFile reads the binary-sniff head first and only reads the rest of
// the file when the head holds no NUL byte. n is the bytes actually read.
func readSearchFile(filePath string) (data []byte, binary bool, n int64, err error) {
	file, err := os.Open(filePath)
	if err != nil {
		return nil, false, 0, err
	}
	defer file.Close()
	head := make([]byte, binarySniffBytes)
	read, err := io.ReadFull(file, head)
	n = int64(read)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, false, n, err
	}
	head = head[:read]
	if looksBinary(head) {
		return nil, true, n, nil
	}
	rest, err := io.ReadAll(file)
	n += int64(len(rest))
	if err != nil {
		return nil, false, n, err
	}
	return append(head, rest...), false, n, nil
}

func looksBinary(data []byte) bool {
	head := data
	if len(head) > binarySniffBytes {
		head = head[:binarySniffBytes]
	}
	return bytes.IndexByte(head, 0) >= 0
}

func truncateAroundMatch(line string, indices []int) string {
	if len(line) <= maxMatchTextBytes {
		return strings.TrimSpace(line)
	}
	startMatch, endMatch := indices[0], indices[1]
	matchBytes := endMatch - startMatch
	slack := maxMatchTextBytes - matchBytes
	if slack < 0 {
		return strings.ToValidUTF8(line[startMatch:startMatch+maxMatchTextBytes], "") + truncMarker
	}
	start := startMatch - slack/2
	if start < 0 {
		start = 0
	}
	stop := start + maxMatchTextBytes
	if stop > len(line) {
		stop = len(line)
		start = stop - maxMatchTextBytes
		if start < 0 {
			start = 0
		}
	}
	text := strings.ToValidUTF8(line[start:stop], "")
	if start > 0 {
		text = truncMarker + text
	}
	if stop < len(line) {
		text += truncMarker
	}
	return strings.TrimSpace(text)
}
