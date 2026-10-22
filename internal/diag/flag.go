package diag

import (
	"fmt"
	"sort"
	"strings"
)

const debugUsage = "usage: gormlin --debug=<module,...|all>"

// UsageError reports a malformed --debug value. The usage text deliberately
// makes the explicit all form visible; a missing value must not imply it.
type UsageError struct {
	Reason string
}

func (e *UsageError) Error() string {
	if e == nil || e.Reason == "" {
		return debugUsage
	}
	return fmt.Sprintf("%s: %s", debugUsage, e.Reason)
}

// UnknownModuleError reports a debug module that is not in the supplied
// registry. Valid is copied from the registry so the error retains the
// evidence used for rejection.
type UnknownModuleError struct {
	Name  string
	Valid []string
}

func (e *UnknownModuleError) Error() string {
	if e == nil {
		return "unknown debug module"
	}
	valid := strings.Join(e.Valid, ", ")
	if valid == "" {
		valid = "<none>"
	}
	return fmt.Sprintf("unknown debug module %q; valid modules: %s", e.Name, valid)
}

// ParseDebugFlag validates and normalizes one --debug value. Names are
// matched exactly after surrounding whitespace is removed. The all sentinel
// is reserved and is valid only as the complete value.
func ParseDebugFlag(value string, registry []string) ([]string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, &UsageError{}
	}
	if value == "all" {
		return []string{"all"}, nil
	}

	registered := make(map[string]struct{}, len(registry))
	for _, name := range registry {
		registered[name] = struct{}{}
	}

	selected := make([]string, 0, strings.Count(value, ",")+1)
	seen := make(map[string]struct{}, cap(selected))
	for _, rawName := range strings.Split(value, ",") {
		name := strings.TrimSpace(rawName)
		if name == "" {
			return nil, &UsageError{Reason: "debug module names may not be empty"}
		}
		if name == "all" {
			return nil, &UsageError{Reason: "all must be requested by itself"}
		}
		if _, ok := registered[name]; !ok {
			return nil, &UnknownModuleError{
				Name:  name,
				Valid: append([]string(nil), registry...),
			}
		}
		if _, ok := seen[name]; ok {
			return nil, &UsageError{Reason: "debug module names may not repeat"}
		}
		seen[name] = struct{}{}
		selected = append(selected, name)
	}
	return selected, nil
}

// RenderDebugList returns the --debug-list body. Registry names are sorted in
// a copy, and the final line documents the only explicit all-modules form.
func RenderDebugList(registry []string) string {
	names := append([]string(nil), registry...)
	sort.Strings(names)

	var out strings.Builder
	for i, name := range names {
		if i > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(name)
	}
	if len(names) > 0 {
		out.WriteByte('\n')
	}
	out.WriteString("all: enable all registered debug modules")
	return out.String()
}
