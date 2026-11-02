//go:build linux

package computeruse

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	stateSettleWait  = 800 * time.Millisecond
	scrollAnywhere   = uint32(6)
	maxAncestorDepth = 64
)

func formatValue(v any) string {
	if f, ok := v.(float64); ok {
		return strconv.FormatFloat(f, 'g', -1, 64)
	}
	return fmt.Sprint(v)
}

func (a *atspi) parent(r atspiRef) (atspiRef, bool) {
	v, err := a.prop(r, ifaceAccessible, "Parent")
	if err != nil {
		return atspiRef{}, false
	}
	parts, ok := v.Value().([]any)
	if !ok || len(parts) != 2 {
		return atspiRef{}, false
	}
	bus, _ := parts[0].(string)
	path, _ := parts[1].(dbus.ObjectPath)
	return atspiRef{bus, path}, bus != "" && path != "" && path != "/org/a11y/atspi/null"
}

// within confirms the element sits under the window's accessibility top-level,
// so an id from another window's observation cannot act on this one.
func (a *atspi) within(top, el atspiRef) bool {
	for cur, depth := el, 0; depth < maxAncestorDepth; depth++ {
		if cur == top {
			return true
		}
		next, ok := a.parent(cur)
		if !ok {
			return false
		}
		cur = next
	}
	return false
}

// awaitState polls an element's state bits until want holds or the wait passes.
func (a *atspi) awaitState(r atspiRef, want func(uint64) bool) (uint64, error) {
	deadline := time.Now().Add(stateSettleWait)
	for {
		bits, err := a.states(r)
		if err != nil || want(bits) || time.Now().After(deadline) {
			return bits, err
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// pickAction chooses the first action whose name contains one of prefer, else
// action 0 only when fallback0. No match is the typed pattern_unavailable.
func (a *atspi) pickAction(r atspiRef, prefer []string, fallback0 bool) (string, int, *linuxFail) {
	names := a.actions(r)
	for _, want := range prefer {
		if i := slices.IndexFunc(names, func(n string) bool { return strings.Contains(strings.ToLower(n), want) }); i >= 0 {
			return names[i], i, nil
		}
	}
	if fallback0 && len(names) > 0 {
		return names[0], 0, nil
	}
	return "", 0, fail("pattern_unavailable", "the element has no matching accessibility action (actions: %v)", names)
}

func (a *atspi) runAction(r atspiRef, prefer []string, fallback0 bool) *linuxFail {
	name, index, f := a.pickAction(r, prefer, fallback0)
	if f != nil {
		return f
	}
	var ok bool
	if err := a.call(r, ifaceAction+".DoAction", int32(index)).Store(&ok); err != nil {
		return failEffect("action_failed", "action %q: %v", name, err)
	}
	if !ok {
		return fail("action_refused", "the application refused action %q", name)
	}
	linuxTrace("ran accessibility action %q (index %d)", name, index)
	return nil
}
