package seam

// SchemaBrowserPageActivated is the host -> shell event published once per
// operator pointer-down in, or focus moved to, a browser tab's web page.
const SchemaBrowserPageActivated = "gormlin.browser.page_activated.v1"

// BrowserPageActivation is the closed set of native observations that report
// the operator moved to the web page.
type BrowserPageActivation string

const (
	// BrowserPageActivatedPointerDown is a mouse button pressed in the page.
	BrowserPageActivatedPointerDown BrowserPageActivation = "pointer_down"
	// BrowserPageActivatedFocus is keyboard focus moved to the page by the
	// system (a click, window activation, traversal or the host's own focus
	// of an operator-shown tab), never by a page navigation.
	BrowserPageActivatedFocus BrowserPageActivation = "focus"
)

// BrowserPageActivatedEvent tells the shell the operator is now in the web
// page, which is a separate native window whose input the shell document
// never sees. It carries the tab and the cause only: no page coordinates,
// no address, no content.
type BrowserPageActivatedEvent struct {
	TabID string                `json:"tab_id"`
	Cause BrowserPageActivation `json:"cause"`
}
