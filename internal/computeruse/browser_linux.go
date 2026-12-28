//go:build linux

package computeruse

import (
	"time"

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

	// Once found, the page's document is read wherever its tab goes: the person
	// may resize it, cover it or switch tabs meanwhile.
	var doc atspiRef
	return inspectStable(req, func(Request) Response {
		if doc.bus == "" {
			if doc, f = x.browserDocument(a, top, xid); f != nil {
				return f.response()
			}
			if doc.bus == "" {
				return Response{OK: true, Window: &child}
			}
		}
		elements, truncated := a.walk(doc, maxInspectNodes)
		if len(elements) == 0 || elements[0].Role != "document_web" {
			return fail("accessibility_tree_not_ready", "browser document changed during inspection").response()
		}
		elements[0].Role = "document"
		return Response{OK: true, Window: &child, Elements: elements, Truncated: truncated}
	})
}

// browserDocument finds the document of the tab whose window is id. AT-SPI
// names no X11 window, so the frame is the one at the tab's place, which every
// tab shares: it is this tab's only if this tab stayed mapped for the lookup.
func (x *x11) browserDocument(a *atspi, top atspiRef, id xproto.Window) (atspiRef, *linuxFail) {
	const lookups = 20 // a resize reaches X11 and AT-SPI at different moments
	mask := []uint32{xproto.EventMaskStructureNotify}
	if err := xproto.ChangeWindowAttributesChecked(x.c, id, xproto.CwEventMask, mask).Check(); err != nil {
		return atspiRef{}, fail("window_stale_or_invalid", "watching browser child %d: %v", id, err)
	}
	var last *linuxFail
	for range lookups {
		child, _, f := x.browserWindows(id)
		if f != nil {
			return atspiRef{}, f
		}
		frame, f := a.browserFrame(top, child.Bounds)
		var doc atspiRef
		if f == nil {
			doc, f = a.browserDocument(frame)
		}
		hidden, watchFail := x.wasHidden(id)
		if watchFail != nil {
			return atspiRef{}, watchFail
		}
		if f == nil && !hidden {
			return doc, nil
		}
		if last = f; hidden {
			last = fail("target_not_visible", "browser child %d was hidden while its document was looked up", id)
		}
		time.Sleep(50 * time.Millisecond)
	}
	return atspiRef{}, last
}

// wasHidden reports whether the watched window was unmapped since the last ask.
func (x *x11) wasHidden(id xproto.Window) (bool, *linuxFail) {
	// The reply arrives after every event the server sent before it.
	if _, err := xproto.GetWindowAttributes(x.c, id).Reply(); err != nil {
		return false, fail("window_stale_or_invalid", "window %d is gone: %v", id, err)
	}
	hidden := false
	for {
		event, err := x.c.PollForEvent()
		if err != nil {
			return false, fail("window_stale_or_invalid", "watching window %d: %v", id, err)
		}
		if event == nil {
			return hidden, nil
		}
		if e, ok := event.(xproto.UnmapNotifyEvent); ok && e.Window == id {
			hidden = true
		}
	}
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
