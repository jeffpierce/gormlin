//go:build windows && cgo

package computeruse

// Chromium exposes several "document" controls in its window before the
// renderer publishes a page. Only its render widget owns the page web area.
// Leave an empty observation for inspectStable while that area is pending.
func inspectBrowserPage(req Request) Response {
	r := nativeInspect(req, true)
	if r.OK && !r.Truncated {
		r.Elements = windowsPageElements(r.Elements)
	}
	return r
}

// cu_inspect_cached walks in preorder. Each subtree ends at the first
// element whose parent is outside it. Keep nested frames inside that tree.
func windowsPageElements(elements []Element) []Element {
	widgets := make(map[string]bool)
	for i, e := range elements {
		if e.ClassName == "Chrome_RenderWidgetHostHWND" {
			widgets[e.ID] = true
		}
		if e.AutomationID != "RootWebArea" || !widgets[e.ParentID] {
			continue
		}
		ids := map[string]bool{e.ID: true}
		end := i + 1
		for end < len(elements) && ids[elements[end].ParentID] {
			ids[elements[end].ID] = true
			end++
		}
		if end == i+1 && (e.Bounds.Width <= 0 || e.Bounds.Height <= 0) {
			continue
		}
		page := elements[i:end]
		page[0].ParentID = ""
		page[0].Role = "document"
		return page
	}
	return nil
}
