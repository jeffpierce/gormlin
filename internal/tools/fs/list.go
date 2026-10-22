package fs

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

var skippedDirs = map[string]bool{".git": true, "node_modules": true, "vendor": true, "target": true}

// List returns files matching pattern. Relative paths resolve from the
// operation's workspace root (internal/workspace.RootFromContext).
func List(ctx context.Context, params map[string]interface{}) (tools.ToolResult, error) {
	pattern, err := requiredString(params, "pattern", "fs.list")
	if err != nil {
		return tools.ToolResult{}, err
	}
	dir := resolveDirectory(ctx, optionalString(params, "directory", ""))
	limit, err := optionalInt(params, "limit", 100, "fs.list")
	if err != nil {
		return tools.ToolResult{}, err
	}

	globExpr := filepath.Clean(pattern)
	if !filepath.IsAbs(pattern) {
		globExpr = filepath.Join(dir, pattern)
	}
	absolute := filepath.IsAbs(pattern)
	matchPattern := filepath.ToSlash(globExpr)
	if !absolute {
		matchPattern, err = filepath.Rel(dir, globExpr)
		if err != nil {
			return tools.ToolResult{}, fmt.Errorf("fs.list: resolve pattern %q: %w", pattern, err)
		}
		matchPattern = filepath.ToSlash(matchPattern)
	}
	patterns, err := expandListBraces(matchPattern)
	if err != nil {
		return tools.ToolResult{}, err
	}
	for _, candidate := range patterns {
		if _, err := matchGlob(candidate, ""); err != nil {
			return tools.ToolResult{}, fmt.Errorf("fs.list: invalid pattern %q: %w", pattern, err)
		}
	}
	walkMissing := false
	if !absolute {
		directoryInfo, statErr := os.Stat(dir)
		if os.IsNotExist(statErr) {
			walkMissing = true
		} else if statErr != nil {
			return tools.ToolResult{}, newToolError(CodePath, fmt.Sprintf("fs.list: cannot read directory %q: %v", dir, statErr), statErr)
		} else if !directoryInfo.IsDir() {
			return tools.ToolResult{}, newToolError(CodePath, fmt.Sprintf("fs.list: directory %q is not a directory", dir), nil)
		}
	}
	walkRoot := dir
	if !walkMissing {
		walkRoot, err = listWalkRoot(dir, patterns, absolute)
		if err != nil {
			return tools.ToolResult{}, err
		}
	}

	slog.DebugContext(ctx, "fs.list starting", "pattern", pattern, "directory", dir, "root", walkRoot)
	var omissions Omissions
	ignorer := newIgnoreState(walkRoot)
	var matches []string
	walkInfo, walkStatErr := os.Stat(walkRoot)
	var walkErr error
	if walkStatErr == nil && (!walkInfo.IsDir() && !absolute) {
		return tools.ToolResult{}, newToolError(CodePath, fmt.Sprintf("fs.list: search root %q is not a directory", walkRoot), nil)
	}
	if walkStatErr != nil && !os.IsNotExist(walkStatErr) {
		return tools.ToolResult{}, newToolError(CodePath, fmt.Sprintf("fs.list: cannot read search root %q: %v", walkRoot, walkStatErr), walkStatErr)
	}
	if walkStatErr == nil && !walkMissing {
		walkErr = filepath.WalkDir(walkRoot, func(filePath string, entry os.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				if !os.IsNotExist(err) {
					omissions.Skipped("unreadable", filePath)
				}
				return nil
			}
			if entry.IsDir() {
				if skippedDirs[entry.Name()] || ignorer.Ignored(filePath, true) {
					return filepath.SkipDir
				}
				return nil
			}
			if ignorer.Ignored(filePath, false) {
				omissions.Skipped("ignored", filePath)
				return nil
			}
			subject := filepath.ToSlash(filePath)
			if !absolute {
				subject, err = filepath.Rel(dir, filePath)
				if err != nil {
					omissions.Skipped("unreadable", filePath)
					return nil
				}
				subject = filepath.ToSlash(subject)
			}
			for _, candidate := range patterns {
				ok, matchErr := matchGlob(candidate, subject)
				if matchErr != nil {
					return matchErr
				}
				if ok {
					matches = append(matches, filePath)
					break
				}
			}
			return nil
		})
	}
	if walkErr != nil {
		if ctx.Err() != nil {
			return tools.ToolResult{}, ctx.Err()
		}
		return tools.ToolResult{}, fmt.Errorf("fs.list: walk %q: %w", walkRoot, walkErr)
	}

	type fileInfo struct {
		Path string `json:"path"`
		Size int64  `json:"size"`
		Mod  int64  `json:"mod_time"`
	}
	results := make([]fileInfo, 0, len(matches))
	for _, filePath := range matches {
		info, statErr := os.Stat(filePath)
		if statErr != nil {
			if !os.IsNotExist(statErr) {
				omissions.Skipped("unreadable", filePath)
			}
			continue
		}
		if info.IsDir() {
			continue
		}
		omissions.Examined++
		results = append(results, fileInfo{Path: filePath, Size: info.Size(), Mod: info.ModTime().Unix()})
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].Mod == results[j].Mod {
			return results[i].Path < results[j].Path
		}
		return results[i].Mod > results[j].Mod
	})
	if limit > 0 && len(results) > limit {
		results = results[:limit]
		omissions.Truncated, omissions.Limit = true, limit
	}
	result := map[string]interface{}{"pattern": globExpr, "count": len(results), "files": results}
	omissions.Report(result)
	slog.InfoContext(ctx, "fs.list complete", "count", len(results), "examined", omissions.Examined, "complete", omissions.Complete())
	return marshalResult(result)
}

func marshalResult(result map[string]interface{}) (tools.ToolResult, error) {
	data, err := json.Marshal(result)
	if err != nil {
		return tools.ToolResult{}, fmt.Errorf("marshal fs result: %w", err)
	}
	return tools.ToolResult{Content: string(data)}, nil
}

func requiredString(params map[string]interface{}, key, op string) (string, error) {
	value, ok := params[key]
	text, isString := value.(string)
	if !ok || !isString || text == "" {
		return "", newToolError(CodePath, fmt.Sprintf("%s requires %q to be a non-empty string", op, key), nil)
	}
	return text, nil
}

func optionalString(params map[string]interface{}, key, fallback string) string {
	if text, ok := params[key].(string); ok && text != "" {
		return text
	}
	return fallback
}

func optionalInt(params map[string]interface{}, key string, fallback int, op string) (int, error) {
	if value, ok := params[key]; ok {
		switch n := value.(type) {
		case int:
			return n, nil
		case int64:
			return int(n), nil
		case float64:
			return int(n), nil
		default:
			return 0, fmt.Errorf("%s: parameter %q must be a number", op, key)
		}
	}
	return fallback, nil
}

// resolveDirectory is the enumerating actions' directory default: an empty
// value means the workspace root itself, so list/search never error on an
// omitted directory the way the mutation actions' resolvePath (delete.go)
// must for an omitted path.
func resolveDirectory(ctx context.Context, value string) string {
	if value == "" {
		value = rootFromContext(ctx)
	}
	if filepath.IsAbs(value) {
		return filepath.Clean(value)
	}
	return filepath.Clean(filepath.Join(rootFromContext(ctx), value))
}

func rootFromContext(ctx context.Context) string {
	if root := workspace.RootFromContext(ctx); root.Path != "" {
		return root.Path
	}
	return "."
}

func globBase(expression string) string {
	base := filepath.Clean(expression)
	for hasGlobMeta(base) {
		parent := filepath.Dir(base)
		if parent == base {
			return base
		}
		base = parent
	}
	return base
}

func hasGlobMeta(value string) bool { return strings.ContainsAny(value, "*?[") }

// matchGlob is shared by list, search globs, and ignore rules. A separator-less
// pattern matches a basename at any depth; ** matches path segments.
func matchGlob(pattern, subject string) (bool, error) {
	pattern = strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(pattern)), "./")
	subject = strings.TrimPrefix(filepath.ToSlash(subject), "./")
	if pattern == "" {
		return true, nil
	}
	for _, segment := range strings.Split(pattern, "/") {
		if segment != "**" {
			if _, err := path.Match(segment, "x"); err != nil {
				return false, fmt.Errorf("the glob %q is not a valid pattern: %w", pattern, err)
			}
		}
	}
	if !strings.Contains(pattern, "/") {
		return path.Match(pattern, path.Base(subject))
	}
	return matchGlobSegments(strings.Split(pattern, "/"), strings.Split(subject, "/")), nil
}

func matchGlobSegments(pattern, subject []string) bool {
	if len(pattern) == 0 {
		return len(subject) == 0
	}
	if pattern[0] == "**" {
		for i := 0; i <= len(subject); i++ {
			if matchGlobSegments(pattern[1:], subject[i:]) {
				return true
			}
		}
		return false
	}
	if len(subject) == 0 {
		return false
	}
	ok, err := path.Match(pattern[0], subject[0])
	return err == nil && ok && matchGlobSegments(pattern[1:], subject[1:])
}
