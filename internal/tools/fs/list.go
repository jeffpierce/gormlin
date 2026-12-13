package fs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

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
	includeIgnored, err := optionalBool(params, "include_ignored", false)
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
		directoryInfo, statErr := statRead(ctx, "list", dir)
		if os.IsNotExist(statErr) {
			walkMissing = true
		} else if readDenied(statErr) {
			return tools.ToolResult{}, statErr
		} else if statErr != nil {
			return tools.ToolResult{}, newToolError(CodePath, fmt.Sprintf("fs.list: cannot read directory %q: %v", dir, statErr), statErr)
		} else if !directoryInfo.IsDir() {
			return tools.ToolResult{}, newToolError(CodePath, fmt.Sprintf("fs.list: directory %q is not a directory", dir), nil)
		}
	}
	walkRoot := dir
	if !walkMissing {
		walkRoot, err = listWalkRoot(ctx, dir, patterns, absolute)
		if err != nil {
			return tools.ToolResult{}, err
		}
	}

	walkInfo, walkStatErr := statRead(ctx, "list", walkRoot)
	if readDenied(walkStatErr) {
		return tools.ToolResult{}, walkStatErr
	}
	slog.DebugContext(ctx, "fs.list starting", "module", fsModule, "pattern", pattern, "directory", dir, "root", walkRoot)
	var omissions Omissions
	// The walk proves each entry before descending or reading it.
	walk := newBoundedWalk(ctx, walkRoot)
	ignorer := newIgnoreState(walkRoot, walkStatErr == nil && !walkInfo.IsDir())
	ignorer.open = walk.ignoreOpener(ctx, "list")
	newest := newestFiles{limit: limit}
	var walkErr error
	if walkStatErr == nil && (!walkInfo.IsDir() && !absolute) {
		return tools.ToolResult{}, newToolError(CodePath, fmt.Sprintf("fs.list: search root %q is not a directory", walkRoot), nil)
	}
	if walkStatErr != nil && !os.IsNotExist(walkStatErr) {
		return tools.ToolResult{}, newToolError(CodePath, fmt.Sprintf("fs.list: cannot read search root %q: %v", walkRoot, walkStatErr), walkStatErr)
	}
	if walkStatErr == nil && !walkMissing {
		walkErr = walk.Walk(ctx, "list", func(filePath string, entry os.DirEntry, err error, item walkItem) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				if !os.IsNotExist(err) {
					omissions.Skipped("unreadable", filePath)
				}
				return nil
			}
			if !item.Admitted() {
				omissions.Skipped("denied", filePath)
				if entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if entry.IsDir() {
				if !includeIgnored && ignorer.Ignored(filePath, true) {
					omissions.Skipped("ignored", filePath)
					return filepath.SkipDir
				}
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
			if !includeIgnored && ignorer.Ignored(filePath, false) {
				omissions.Skipped("ignored", filePath)
				// Say what the ignore rules hid: a withheld file that matches the
				// caller's pattern is reported by name, not just counted.
				for _, candidate := range patterns {
					if ok, _ := matchGlob(candidate, subject); ok {
						omissions.IgnoredMatch(subject)
						break
					}
				}
				return nil
			}
			for _, candidate := range patterns {
				ok, matchErr := matchGlob(candidate, subject)
				if matchErr != nil {
					return matchErr
				}
				if ok {
					// Stat while walking (the walk checks Stop on every entry)
					// and keep only the newest `limit`; nothing unbounded runs
					// after the walk.
					info, statErr := item.Info()
					if errors.Is(statErr, errEntryDenied) {
						omissions.Skipped("denied", filePath)
						return nil
					}
					if statErr != nil {
						if !os.IsNotExist(statErr) {
							omissions.Skipped("unreadable", filePath)
						}
						return nil
					}
					if info.IsDir() {
						return nil
					}
					omissions.Examined++
					newest.add(listedFile{Path: filePath, Size: info.Size(), Mod: info.ModTime().Unix()})
					break
				}
			}
			return nil
		})
	}
	if walkErr != nil {
		if readDenied(walkErr) {
			return tools.ToolResult{}, walkErr
		}
		if ctx.Err() != nil {
			return tools.ToolResult{}, ctx.Err()
		}
		return tools.ToolResult{}, fmt.Errorf("fs.list: walk %q: %w", walkRoot, walkErr)
	}

	results := newest.sorted()
	if newest.truncated() {
		omissions.Truncated, omissions.Limit = true, limit
	}
	result := map[string]interface{}{"pattern": globExpr, "count": len(results), "files": results}
	omissions.Report(result)
	if notice := ignoredNotice(&omissions, false, len(results)); notice != "" {
		result["notice"] = notice
		slog.InfoContext(ctx, "fs.list withheld gitignored entries", "module", fsModule, "pattern", pattern, "directory", dir,
			"ignored", omissions.Ignored, "ignored_matches", omissions.IgnoredMatchCount, "count", len(results))
	}
	if notice := walk.notice(); notice != "" {
		if previous, ok := result["notice"].(string); ok && previous != "" {
			notice = previous + " " + notice
		}
		result["notice"] = notice
	}
	slog.InfoContext(ctx, "fs.list complete", "module", fsModule, "count", len(results), "examined", omissions.Examined, "complete", omissions.Complete(), "ignored", omissions.Ignored, "include_ignored", includeIgnored)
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
