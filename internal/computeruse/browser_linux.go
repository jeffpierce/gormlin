//go:build linux

package computeruse

import (
	"github.com/godbus/dbus/v5"
	"github.com/jezek/xgb/xproto"
)

// CEF embeds a child XID in the Views shell. AT-SPI exposes it as a frame,
// alongside the shell's own web document. Never inspect the shell as a page.
func linuxBrowserInspect(req Request) Response {
	x, f := openX11()
	if f != nil {
		return f.response()
	}
	defer x.close()
	xid, f := parseWindowID(req.WindowID)
	if f != nil {
		return f.response()
	}
	child, shell, f := x.browserWindows(xid)
	if f != nil {
		return f.response()
	}
	a, f := openAtspi()
	if f != nil {
		return f.response()
	}
	defer a.close()
	top, f := a.findWindow(shell)
	if f != nil {
		return f.response()
	}

	result := inspectStable(req, func(Request) Response {
		frame, f := a.browserFrame(top, child.Bounds)
		if f != nil {
			return f.response()
		}
		doc, f := a.browserDocument(frame)
		if f != nil {
			return f.response()
		}
		if doc.bus == "" {
			return Response{OK: true, Window: &child}
		}
		elements, truncated := a.walk(doc, maxInspectNodes)
		if len(elements) == 0 || elements[0].Role != "document_web" {
			return fail("accessibility_tree_not_ready", "browser document changed during inspection").response()
		}
		elements[0].Role = "document"
		return Response{OK: true, Window: &child, Elements: elements, Truncated: truncated}
	})
	if !result.OK {
		return result
	}
	after, owner, f := x.browserWindows(xid)
	if f != nil {
		return f.response()
	}
	if owner.ID != shell.ID || owner.ProcessID != shell.ProcessID {
		return fail("window_stale_or_invalid", "browser owner changed during accessibility read").response()
	}
	if after.Bounds != child.Bounds {
		return fail("stale_context", "browser bounds changed during accessibility read").response()
	}
	return result
}

func (x *x11) browserWindows(id xproto.Window) (Window, Window, *linuxFail) {
	tree, err := xproto.QueryTree(x.c, id).Reply()
	if err != nil {
		return Window{}, Window{}, fail("window_stale_or_invalid", "querying browser child %d: %v", id, err)
	}
	if tree.Parent == x.root {
		return Window{}, Window{}, fail("window_stale_or_invalid", "browser child %d has no shell", id)
	}
	visible, f := x.viewable(id)
	if f != nil {
		return Window{}, Window{}, f
	}
	if !visible {
		return Window{}, Window{}, fail("target_not_visible", "browser child %d is hidden", id)
	}
	shell, _, f := x.windowInfo(tree.Parent)
	if f != nil {
		return Window{}, Window{}, f
	}
	if shell.ProcessID == 0 {
		return Window{}, Window{}, fail("accessibility_window_not_found", "browser shell has no process ID")
	}
	child, _, f := x.windowInfo(id)
	return child, shell, f
}

func (a *atspi) browserFrame(top atspiRef, bounds Rect) (atspiRef, *linuxFail) {
	children, err := a.children(top)
	if err != nil {
		return atspiRef{}, fail("linux_atspi_unavailable", "listing browser frames: %v", err)
	}
	if len(children) > maxLinuxWindows {
		return atspiRef{}, fail("accessibility_window_ambiguous", "browser frame list exceeds %d entries", maxLinuxWindows)
	}
	var frame atspiRef
	for _, c := range children {
		if c.bus != top.bus || a.roleName(c) != "frame" {
			continue
		}
		box, ok := a.extents(c)
		if !ok || box != bounds {
			continue
		}
		states, err := a.states(c)
		if err != nil || !hasState(states, stShowing) {
			continue
		}
		if frame.bus != "" {
			return atspiRef{}, fail("accessibility_window_ambiguous", "multiple browser frames at %v", bounds)
		}
		frame = c
	}
	if frame.bus == "" {
		return frame, fail("accessibility_window_not_found", "no browser frame at %v among %d children", bounds, len(children))
	}
	return frame, nil
}

// Chromium can report a null child for this frame. Its EMBEDS relation
// identifies the page directly, without traversing browser controls.
func (a *atspi) browserDocument(frame atspiRef) (atspiRef, *linuxFail) {
	const embeds = 13 // ATSPI_RELATION_EMBEDS
	var relations []struct {
		Kind    uint32
		Targets []struct {
			Bus  string
			Path dbus.ObjectPath
		}
	}
	if err := a.call(frame, ifaceAccessible+".GetRelationSet").Store(&relations); err != nil {
		return atspiRef{}, fail("linux_atspi_unavailable", "reading browser frame relations: %v", err)
	}
	var doc atspiRef
	for _, rel := range relations {
		if rel.Kind != embeds {
			continue
		}
		if doc.bus != "" || len(rel.Targets) != 1 || rel.Targets[0].Bus != frame.bus {
			return atspiRef{}, fail("accessibility_window_ambiguous", "browser frame has no unique local document")
		}
		doc = atspiRef{bus: frame.bus, path: rel.Targets[0].Path}
	}
	return doc, nil
}
