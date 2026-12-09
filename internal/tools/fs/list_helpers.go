package fs

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
	"path"
	"path/filepath"
	"strings"
)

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
