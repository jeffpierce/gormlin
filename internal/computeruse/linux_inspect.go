//go:build linux

package computeruse

import (
	"strings"

	"github.com/godbus/dbus/v5"
)

const (
	maxElementText = 2048
)

var atspiRegistryRoot = atspiRef{"org.a11y.atspi.Registry", "/org/a11y/atspi/accessible/root"}

func elementID(r atspiRef) string { return r.bus + "|" + string(r.path) }

func parseElementID(id string) (atspiRef, *linuxFail) {
	bus, path, ok := strings.Cut(id, "|")
	if !ok || bus == "" || !dbus.ObjectPath(path).IsValid() {
		return atspiRef{}, fail("element_stale_or_invalid", "element id %q is not an accessibility element id", id)
	}
	return atspiRef{bus, dbus.ObjectPath(path)}, nil
}

func (a *atspi) busPID(bus string) uint32 {
	var pid uint32
	if err := a.conn.BusObject().Call("org.freedesktop.DBus.GetConnectionUnixProcessID", 0, bus).Store(&pid); err != nil {
		return 0
	}
	return pid
}

// findWindow maps an X11 window to its accessibility top-level. It matches by
// exact title, narrows by process id when both sides know one, then by exact
// screen bounds. No match or more than one is a typed failure, never a guess.
func (a *atspi) findWindow(win Window) (atspiRef, *linuxFail) {
	apps, err := a.children(atspiRegistryRoot)
	if err != nil {
		return atspiRef{}, fail("linux_atspi_unavailable", "listing accessibility applications: %v", err)
	}
	var named []atspiRef
	for _, app := range apps {
		tops, err := a.children(app)
		if err != nil {
			linuxTrace("application %s children unreadable: %v", app.bus, err)
			continue
		}
		for _, top := range tops {
			if a.name(top) == win.Title {
				named = append(named, top)
			}
		}
	}
	candidates := named
	if win.ProcessID != 0 {
		var byPID []atspiRef
		for _, c := range named {
			if a.busPID(c.bus) == win.ProcessID {
				byPID = append(byPID, c)
			}
		}
		candidates = byPID
	}
	if len(candidates) > 1 {
		var exact []atspiRef
		for _, c := range candidates {
			if e, ok := a.extents(c); ok && e == win.Bounds {
				exact = append(exact, c)
			}
		}
		candidates = exact
	}
	linuxTrace("accessibility match for %q pid=%d: %d applications, %d title matches, %d candidates", win.Title, win.ProcessID, len(apps), len(named), len(candidates))
	switch len(candidates) {
	case 1:
		return candidates[0], nil
	case 0:
		return atspiRef{}, fail("accessibility_window_not_found", "no accessibility top-level named %q (pid %d) among %d applications; this window's toolkit may not expose AT-SPI, use screenshot and pointer actions", win.Title, win.ProcessID, len(apps))
	}
	return atspiRef{}, fail("accessibility_window_ambiguous", "%d accessibility top-levels match %q and its bounds", len(candidates), win.Title)
}

func linuxInspect(req Request) Response {
	limit := req.MaxNodes
	if limit == 0 {
		limit = maxInspectNodes
	}
	if limit < 1 || limit > maxInspectNodes {
		return Response{Cause: "max_nodes_out_of_range"}
	}
	x, f := openX11()
	if f != nil {
		return f.response()
	}
	defer x.close()
	xw, f := parseWindowID(req.WindowID)
	if f != nil {
		return f.response()
	}
	win, winTrunc, f := x.windowInfo(xw)
	if f != nil {
		return f.response()
	}
	a, f := openAtspi()
	if f != nil {
		return f.response()
	}
	defer a.close()
	top, f := a.findWindow(win)
	if f != nil {
		return f.response()
	}
	elements, truncated := a.walk(top, limit)
	text, textTrunc := a.textTarget(req.ElementID, elements)
	after, _, f := x.windowInfo(xw)
	if f != nil {
		return f.response()
	}
	linuxTrace("inspected window %d: %d elements, truncated=%v", xw, len(elements), truncated)
	return Response{OK: true, Window: &after, Elements: elements, Text: text, Truncated: truncated || textTrunc || winTrunc}
}

func (a *atspi) textTarget(wanted string, elements []Element) (string, bool) {
	for _, e := range elements {
		if (wanted != "" && e.ID == wanted) || (wanted == "" && e.Focused && hasPattern(e, "text")) {
			if e.Password {
				return "", false
			}
			if ref, f := parseElementID(e.ID); f == nil {
				return a.text(ref, 32768)
			}
		}
	}
	return "", false
}

func hasPattern(e Element, p string) bool {
	for _, x := range e.Patterns {
		if x == p {
			return true
		}
	}
	return false
}

// walk reads the tree breadth-first. A subtree that is not showing is listed
// but not entered: hidden pages and collapsed menus are noise for the model.
func (a *atspi) walk(top atspiRef, limit int) ([]Element, bool) {
	type item struct {
		ref    atspiRef
		parent string
	}
	queue := []item{{top, ""}}
	var out []Element
	for len(queue) > 0 {
		if len(out) >= limit {
			return out, true
		}
		it := queue[0]
		queue = queue[1:]
		e, showing := a.element(it.ref, it.parent)
		out = append(out, e)
		if !showing && it.parent != "" {
			continue
		}
		kids, err := a.children(it.ref)
		if err != nil {
			linuxTrace("children of %s unreadable: %v", e.ID, err)
			continue
		}
		for _, k := range kids {
			queue = append(queue, item{k, e.ID})
		}
	}
	return out, false
}

func (a *atspi) element(r atspiRef, parent string) (Element, bool) {
	bits, err := a.states(r)
	if err != nil {
		linuxTrace("state of %s unreadable: %v", elementID(r), err)
	}
	ifaces := a.interfaces(r)
	e := Element{ID: elementID(r), ParentID: parent, Name: a.name(r), Description: a.description(r), Role: a.roleName(r),
		Enabled: hasState(bits, stEnabled), Focused: hasState(bits, stFocused), Password: false}
	e.Password = e.Role == "password_text"
	if ifaces[ifaceComponent] {
		if b, ok := a.extents(r); ok {
			e.Bounds = b
		}
	}
	e.Offscreen = !hasState(bits, stShowing)
	e.Patterns = patternsFor(ifaces, e.Role, bits)
	if checkable(e.Role, bits) {
		e.ToggleState = map[bool]string{true: "on", false: "off"}[hasState(bits, stChecked)]
		if hasState(bits, stIndeterminate) {
			e.ToggleState = "indeterminate"
		}
	}
	if hasState(bits, stExpandable) {
		e.ExpandState = map[bool]string{true: "expanded", false: "collapsed"}[hasState(bits, stExpanded)]
	}
	if hasState(bits, stSelectable) {
		sel := hasState(bits, stSelected)
		e.Selected = &sel
	}
	if ifaces[ifaceText] {
		ro := hasState(bits, stReadOnly) || !hasState(bits, stEditable)
		e.ReadOnly = &ro
		if !e.Password {
			e.Value, _ = a.text(r, maxElementText)
		}
	} else if ifaces[ifaceValue] && !e.Password {
		if v, err := a.prop(r, ifaceValue, "CurrentValue"); err == nil {
			e.Value = formatValue(v.Value())
		}
	}
	return e, hasState(bits, stShowing)
}

func patternsFor(ifaces map[string]bool, role string, bits uint64) []string {
	var p []string
	if ifaces[ifaceAction] {
		p = append(p, "invoke")
	}
	if ifaces[ifaceText] && role != "password_text" {
		p = append(p, "text")
	}
	if ifaces[ifaceEditable] || ifaces[ifaceValue] {
		p = append(p, "set_value")
	}
	if checkable(role, bits) {
		p = append(p, "toggle")
	}
	if hasState(bits, stSelectable) {
		p = append(p, "select")
	}
	if hasState(bits, stExpandable) {
		p = append(p, "expand", "collapse")
	}
	if ifaces[ifaceComponent] {
		p = append(p, "focus", "scroll_into_view")
	}
	return p
}

// checkable is true for a toggleable control. GTK3 reports a check box with the
// CHECKED state but not CHECKABLE, so the role counts as well as the state.
func checkable(role string, bits uint64) bool {
	switch role {
	case "check_box", "radio_button", "toggle_button", "check_menu_item", "radio_menu_item", "switch":
		return true
	}
	return hasState(bits, stCheckable)
}
