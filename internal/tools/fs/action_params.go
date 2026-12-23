package fs

import (
	"fmt"
	"slices"
	"sort"
)

// The shared flat tool schema exposes fields from seven actions. Reject a
// field owned by another action before policy or filesystem work: otherwise
// a plausible successful result can silently ignore the caller's scope.
var actionFields = map[string][]string{
	"read":   {"path", "offset", "limit", "pages"},
	"write":  {"path", "content", "append", "hash", "overwrite"},
	"edit":   {"path", "hash", "edits"},
	"list":   {"pattern", "path", "limit", "include_ignored"},
	"search": {"pattern", "path", "glob", "limit", "include_ignored"},
	"delete": {"path", "recursive"},
	"move":   {"source", "destination", "copy", "overwrite"},
}

func validateActionParams(action string, params map[string]any) error {
	allowed, known := actionFields[action]
	if !known {
		return nil // Preserve the dispatcher's unknown-action decision path.
	}
	keys := make([]string, 0, len(params))
	for key := range params {
		if key != "action" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		if slices.Contains(allowed, key) {
			continue
		}
		if (action == "list" || action == "search") && key == "directory" {
			return newToolError(CodePath, fmt.Sprintf(`fs %s does not accept directory; use path instead, e.g. {"action":%q,"path":"sub","pattern":"example.txt"}`, action, action), nil)
		}
		return newToolError(CodePath, fmt.Sprintf("fs %s does not accept %q; use only %v", action, key, allowed), nil)
	}
	for _, key := range []string{"path", "glob"} {
		if value, supplied := params[key]; supplied {
			if _, valid := value.(string); !valid {
				return newToolError(CodePath, fmt.Sprintf("fs %s requires %q to be a string", action, key), nil)
			}
		}
	}
	if action == "list" || action == "search" {
		if _, err := optionalBool(params, "include_ignored", false); err != nil {
			return err
		}
		if _, err := requireString(params, "pattern"); err != nil {
			return err
		}
	}
	return nil
}
