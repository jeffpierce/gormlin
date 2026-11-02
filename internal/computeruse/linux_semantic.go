//go:build linux

package computeruse

import (
	"strconv"

	"github.com/godbus/dbus/v5"
)

var (
	clickNames  = []string{"click", "press", "activate", "invoke", "jump", "open"}
	expandNames = []string{"expand", "collapse", "open", "toggle", "click", "activate", "press"}
)

// linuxSemantic performs one accessibility action (invoke, set_value, toggle,
// select, expand, collapse, scroll_into_view, focus) on an element of a window
// the model observed. The element must sit under that window's top-level and
// be live; the resulting state is read back for every action that has one.
func linuxSemantic(req Request) Response {
	x, f := openX11()
	if f != nil {
		return f.response()
	}
	defer x.close()
	xw, f := parseWindowID(req.WindowID)
	if f != nil {
		return f.response()
	}
	win, _, f := x.windowInfo(xw)
	if f != nil {
		return f.response()
	}
	el, f := parseElementID(req.ElementID)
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
	bits, err := a.states(el)
	if err != nil {
		return fail("element_stale_or_invalid", "the element is gone: %v", err).response()
	}
	if !a.within(top, el) {
		return fail("element_not_in_window", "the element is not under window %d's accessibility top-level", xw).response()
	}
	if f = a.perform(req, el, bits); f != nil {
		linuxTrace("semantic %s on %s failed: %s", req.Action, req.ElementID, f.cause)
		return f.response()
	}
	linuxTrace("semantic %s on %s done", req.Action, req.ElementID)
	return Response{OK: true, EffectPossible: true, ObservationID: req.ObservationID}
}

func (a *atspi) perform(req Request, el atspiRef, bits uint64) *linuxFail {
	ifaces := a.interfaces(el)
	switch req.Action {
	case "invoke":
		return a.runAction(el, clickNames, true)
	case "set_value":
		return a.setValue(el, ifaces, req.Text)
	case "toggle":
		if !checkable(a.roleName(el), bits) {
			return fail("pattern_unavailable", "the element is not checkable")
		}
		if f := a.runAction(el, clickNames, true); f != nil {
			return f
		}
		now, err := a.awaitState(el, func(b uint64) bool { return hasState(b, stChecked) != hasState(bits, stChecked) })
		if err != nil || hasState(now, stChecked) == hasState(bits, stChecked) {
			return failEffect("toggle_state_unchanged", "the checked state did not change after the action (err=%v)", err)
		}
		return nil
	case "expand", "collapse":
		return a.expand(el, bits, req.Action == "expand")
	case "select":
		return a.selectElement(el, bits)
	case "focus":
		return a.focus(el, ifaces)
	case "scroll_into_view":
		if !ifaces[ifaceComponent] {
			return fail("pattern_unavailable", "the element has no Component interface")
		}
		var ok bool
		if err := a.call(el, ifaceComponent+".ScrollTo", scrollAnywhere).Store(&ok); err != nil {
			return failEffect("action_failed", "ScrollTo: %v", err)
		}
		if !ok {
			return fail("action_refused", "the application refused ScrollTo")
		}
		return nil
	case "scroll":
		return fail("scroll_pattern_unavailable", "AT-SPI has no scroll-by-amount on an element; scroll with window-local x/y instead")
	}
	return fail("unsupported_action", "semantic action %s", req.Action)
}

func (a *atspi) expand(el atspiRef, bits uint64, want bool) *linuxFail {
	if !hasState(bits, stExpandable) {
		return fail("pattern_unavailable", "the element is not expandable")
	}
	if hasState(bits, stExpanded) == want {
		return nil
	}
	if f := a.runAction(el, expandNames, true); f != nil {
		return f
	}
	now, err := a.awaitState(el, func(b uint64) bool { return hasState(b, stExpanded) == want })
	if err != nil || hasState(now, stExpanded) != want {
		return failEffect("expand_state_unchanged", "the element did not become expanded=%v (err=%v)", want, err)
	}
	return nil
}

func (a *atspi) selectElement(el atspiRef, bits uint64) *linuxFail {
	if !hasState(bits, stSelectable) {
		return fail("pattern_unavailable", "the element is not selectable")
	}
	if parent, ok := a.parent(el); ok && a.interfaces(parent)[ifaceSelection] {
		var index int32
		if err := a.call(el, ifaceAccessible+".GetIndexInParent").Store(&index); err != nil {
			return fail("action_failed", "GetIndexInParent: %v", err)
		}
		var ok bool
		if err := a.call(parent, ifaceSelection+".SelectChild", index).Store(&ok); err != nil || !ok {
			return fail("action_refused", "parent Selection.SelectChild(%d) failed (ok=%v err=%v)", index, ok, err)
		}
	} else if f := a.runAction(el, append([]string{"select"}, clickNames...), false); f != nil {
		return f
	}
	now, err := a.awaitState(el, func(b uint64) bool { return hasState(b, stSelected) })
	if err != nil || !hasState(now, stSelected) {
		return failEffect("select_state_unchanged", "the element is not selected after the action (err=%v)", err)
	}
	return nil
}

func (a *atspi) focus(el atspiRef, ifaces map[string]bool) *linuxFail {
	if !ifaces[ifaceComponent] {
		return fail("pattern_unavailable", "the element has no Component interface")
	}
	var ok bool
	if err := a.call(el, ifaceComponent+".GrabFocus").Store(&ok); err != nil || !ok {
		return fail("action_refused", "GrabFocus refused (ok=%v err=%v)", ok, err)
	}
	now, err := a.awaitState(el, func(b uint64) bool { return hasState(b, stFocused) })
	if err != nil || !hasState(now, stFocused) {
		return failEffect("focus_not_taken", "the element did not report focus after GrabFocus (err=%v)", err)
	}
	return nil
}

func (a *atspi) setValue(el atspiRef, ifaces map[string]bool, text string) *linuxFail {
	switch {
	case ifaces[ifaceEditable]:
		var ok bool
		if err := a.call(el, ifaceEditable+".SetTextContents", text).Store(&ok); err != nil || !ok {
			return fail("action_refused", "SetTextContents refused (ok=%v err=%v)", ok, err)
		}
		if ifaces[ifaceText] {
			got, _ := a.text(el, len(text)+1)
			if got != text {
				return failEffect("set_value_readback_mismatch", "the element reads back %d characters after SetTextContents of %d", len([]rune(got)), len([]rune(text)))
			}
		}
		return nil
	case ifaces[ifaceValue]:
		n, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return fail("value_not_numeric", "the element takes a number, got %q", text)
		}
		ctx, cancel := dbusTimeout()
		defer cancel()
		call := a.conn.Object(el.bus, el.path).CallWithContext(ctx, "org.freedesktop.DBus.Properties.Set", 0, ifaceValue, "CurrentValue", dbus.MakeVariant(n))
		if call.Err != nil {
			return fail("action_refused", "setting CurrentValue: %v", call.Err)
		}
		return nil
	}
	return fail("pattern_unavailable", "the element is neither editable text nor a value")
}
