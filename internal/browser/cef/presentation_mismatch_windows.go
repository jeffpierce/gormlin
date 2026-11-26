package cef

import "image"

const paneTolerance = 2

type observedPresentationWindow struct {
	HWND       uintptr            `json:"hwnd"`
	Window     *image.Rectangle   `json:"window_rect_shell_client"`
	Client     *image.Rectangle   `json:"client_rect"`
	Visible    bool               `json:"visible"`
	Iconic     bool               `json:"iconic"`
	Style      *presentationStyle `json:"style"`
	RegionType string             `json:"region_type"`
	Region     *image.Rectangle   `json:"region_box_window_relative"`
}

type presentationStyle struct {
	Visible      bool `json:"ws_visible"`
	ClipSiblings bool `json:"ws_clipsiblings"`
	ClipChildren bool `json:"ws_clipchildren"`
}

func paneRect(rect Rect) image.Rectangle {
	x, y := int(rect.X), int(rect.Y)
	return image.Rectangle{Min: image.Pt(x, y), Max: image.Pt(x+int(rect.W), y+int(rect.H))}
}

func presentationMismatch(pane, chrome image.Rectangle, paneVisible bool, page, shell, renderer observedPresentationWindow) (reasons, effects []string) {
	if !paneVisible && page.Visible {
		reasons = append(reasons, "page_visible_while_pane_hidden")
		effects = append(effects, "page_may_cover_chat_or_shell_controls")
	}
	if !pane.Empty() && page.Window != nil {
		allowed := pane.Inset(-paneTolerance)
		paint := *page.Window
		if !paint.In(allowed) {
			reasons = append(reasons, "page_window_outside_pane")
			effects = append(effects, "page_may_cover_chat_or_shell_controls")
		}
		if page.Region != nil {
			region := page.Region.Add(page.Window.Min)
			if !region.In(allowed) {
				reasons = append(reasons, "page_region_outside_pane")
				effects = append(effects, "page_clip_may_extend_outside_browser_pane")
			}
			paint = paint.Intersect(region)
		}
		if page.Visible && paint.Overlaps(chrome) {
			reasons = append(reasons, "page_covers_shell_chrome")
			effects = append(effects, "titlebar_or_tab_strip_may_be_covered")
		}
	}
	for _, layer := range []struct {
		window observedPresentationWindow
		name   string
	}{{shell, "shell"}, {renderer, "shell_renderer"}} {
		w := layer.window
		if w.HWND == 0 || (w.Client == nil && w.Window == nil && w.Style == nil) {
			continue // Native read failure or optional renderer pending.
		}
		zeroSize := (w.Client != nil && w.Client.Empty()) || (w.Window != nil && w.Window.Empty())
		if !w.Visible {
			reasons = append(reasons, layer.name+"_hidden")
		}
		if w.Iconic {
			reasons = append(reasons, layer.name+"_iconic")
		}
		if zeroSize {
			reasons = append(reasons, layer.name+"_zero_size")
		}
		if !w.Visible || w.Iconic || zeroSize {
			effects = append(effects, "chat_and_shell_controls_may_be_invisible")
		}
	}
	return reasons, effects
}

func outsideBrowserPane(point image.Point, pane image.Rectangle, visible bool) bool {
	return !visible || !point.In(pane)
}
