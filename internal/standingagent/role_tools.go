package standingagent

import (
	"reflect"
	"regexp"
	"strconv"
	"strings"
)

// A role entry may begin with one tool-list line in TOON's inline array form:
//
//	tools[3]: fs,palace_memory.query,exec
//
// Each item is "*", a tool family, or "family.action". The line is not part of
// the role's prose: ParseRoleTools returns the rest as the role text. An entry
// that does not start with "tools[" has no list and grants every tool. Only
// Prime may write a list (internal/palace enforces that at the write).
const roleToolsPrefix = "tools["

var roleToolSubject = regexp.MustCompile(`^(\*|[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)?)$`)

// ParseRoleTools splits a role entry into its tool list and its prose. list is
// nil when the entry has no list; an empty non-nil list grants no tools.
func ParseRoleTools(content string) (list []string, prose string, err error) {
	if !strings.HasPrefix(content, roleToolsPrefix) {
		return nil, content, nil
	}
	line, rest, _ := strings.Cut(content, "\n")
	line = strings.TrimSuffix(line, "\r")
	header, raw, ok := strings.Cut(line, ":")
	if !ok || !strings.HasSuffix(header, "]") {
		return nil, content, protocol("role tool list must read tools[n]: a,b,c")
	}
	n, convErr := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(header, roleToolsPrefix), "]"))
	if convErr != nil || n < 0 {
		return nil, content, protocol("role tool list has an invalid length")
	}
	list = []string{}
	if raw = strings.TrimSpace(raw); raw != "" {
		for _, item := range strings.Split(raw, ",") {
			item = strings.TrimSpace(item)
			if !roleToolSubject.MatchString(item) {
				return nil, content, protocol("role tool list item " + strconv.Quote(item) + " is not *, a tool family or family.action")
			}
			list = append(list, item)
		}
	}
	if len(list) != n {
		return nil, content, protocol("role tool list length does not match its items")
	}
	return list, rest, nil
}

// RoleToolsChanged reports whether two role entry bodies carry different tool
// lists. A body whose list cannot be read counts as changed, so a malformed
// list never slips past the Prime-only write check.
func RoleToolsChanged(before, after string) bool {
	oldList, _, oldErr := ParseRoleTools(before)
	newList, _, newErr := ParseRoleTools(after)
	if oldErr != nil || newErr != nil {
		return before != after
	}
	return !reflect.DeepEqual(oldList, newList)
}
