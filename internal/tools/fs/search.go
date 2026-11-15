package fs

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const maxSearchFileBytes = 5 * 1024 * 1024

// binarySniffBytes is the portable NUL-byte head sniff used to avoid treating
// archives and executables as giant text lines.
const binarySniffBytes = 8 * 1024
const maxMatchTextBytes = 400
const truncMarker = "[...]"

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
	ignorer := newIgnoreState(dir)
	slog.DebugContext(ctx, "fs.search starting", "module", fsModule, "pattern", pattern, "directory", dir, "glob", glob)
	walkErr := filepath.WalkDir(dir, func(filePath string, entry os.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			omissions.Skipped("unreadable", filePath)
			return nil
		}
		if entry.IsDir() {
			if ignorer.Ignored(filePath, true) {
				omissions.Skipped("ignored", filePath)
				return filepath.SkipDir
			}
			return nil
		}
		if ignorer.Ignored(filePath, false) {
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
		data, readErr := os.ReadFile(filePath)
		if readErr != nil {
			omissions.Skipped("unreadable", filePath)
			return nil
		}
		omissions.Examined++
		if looksBinary(data) {
			omissions.Skipped("binary", filePath)
			return nil
		}
		for lineNumber, line := range strings.Split(string(data), "\n") {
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
		if ctx.Err() != nil {
			return tools.ToolResult{}, ctx.Err()
		}
		return tools.ToolResult{}, fmt.Errorf("fs.search: walk %q: %w", dir, walkErr)
	}
	result := map[string]interface{}{"pattern": pattern, "count": len(matches), "matches": matches}
	omissions.Report(result)
	slog.InfoContext(ctx, "fs.search complete", "module", fsModule, "count", len(matches), "examined", omissions.Examined, "complete", omissions.Complete())
	return marshalResult(result)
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

type ignoreRule struct {
	pattern                   string
	negate, dirOnly, anchored bool
}

type ignoreState struct {
	root  string
	rules map[string][]ignoreRule
}

func newIgnoreState(root string) *ignoreState {
	root, _ = filepath.Abs(root)
	if info, err := os.Stat(root); err == nil && !info.IsDir() {
		root = filepath.Dir(root)
	}
	return &ignoreState{root: filepath.Clean(root), rules: make(map[string][]ignoreRule)}
}

func (s *ignoreState) load(dir string) {
	if _, ok := s.rules[dir]; ok {
		return
	}
	data, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		s.rules[dir] = nil
		return
	}
	var rules []ignoreRule
	for _, raw := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		rule := ignoreRule{}
		if strings.HasPrefix(line, "!") {
			rule.negate, line = true, line[1:]
		}
		if strings.HasSuffix(line, "/") {
			rule.dirOnly, line = true, strings.TrimSuffix(line, "/")
		}
		if strings.HasPrefix(line, "/") {
			rule.anchored, line = true, strings.TrimPrefix(line, "/")
		} else {
			rule.anchored = strings.Contains(line, "/")
		}
		if line != "" {
			rule.pattern = line
			rules = append(rules, rule)
		}
	}
	s.rules[dir] = rules
}

func (s *ignoreState) Ignored(filePath string, isDir bool) bool {
	filePath, err := filepath.Abs(filePath)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(s.root, filePath)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	ignored := false
	for i := 0; i < len(parts); i++ {
		dir := s.root
		if i > 0 {
			dir = filepath.Join(append([]string{s.root}, parts[:i]...)...)
		}
		s.load(dir)
		for _, rule := range s.rules[dir] {
			if rule.dirOnly && !isDir {
				continue
			}
			subject := strings.Join(parts[i:], "/")
			if !rule.anchored && !strings.Contains(rule.pattern, "/") {
				subject = filepath.Base(subject)
			}
			matched, _ := matchGlob(rule.pattern, subject)
			if rule.anchored {
				matched = matchGlobSegments(strings.Split(rule.pattern, "/"), strings.Split(subject, "/"))
			}
			if matched {
				ignored = !rule.negate
			}
		}
	}
	return ignored
}
