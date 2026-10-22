package seam

import (
	"strings"
	"unicode/utf8"
)

// BrowserReadContext identifies one main-frame V8 context. The native renderer
// owns these coordinates; page JavaScript never supplies them. A context may
// survive DOM replacement (for example document.open), so this is not a DOM
// mutation revision or a delivery fence for native mouse/keyboard events.
type BrowserReadContext struct {
	BrowserID  int64  `json:"browser_id"`
	FrameID    string `json:"frame_id"`
	RendererID string `json:"renderer_id"`
	ContextID  string `json:"context_id"`
}

func (c BrowserReadContext) Valid() bool {
	validID := func(value string) bool {
		return value != "" && len(value) <= 128 && utf8.ValidString(value) && !strings.ContainsRune(value, 0)
	}
	return c.BrowserID > 0 && c.BrowserID <= 2147483647 &&
		validID(c.FrameID) && validID(c.RendererID) && validID(c.ContextID)
}
