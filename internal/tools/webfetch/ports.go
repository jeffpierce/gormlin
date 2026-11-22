// Package webfetch is the agent web_fetch tool: it loads one http(s) page in
// a windowless browser that is not the daily-driver browser, waits for load
// plus a bounded settle, and returns the rendered text inside an untrusted
// frame. The browser engine is reached through the Opener port.
package webfetch

import "context"

// EventKind is what a fetch browser reports while it loads.
type EventKind int

const (
	EventLoadEnd    EventKind = iota + 1 // Aux = HTTP status
	EventLoadError                       // Aux = net error code
	EventDownload                        // a download was refused
	EventPopup                           // a popup was refused
	EventRenderGone                      // renderer process died; Aux = termination status
)

// Event is one report from a fetch browser.
type Event struct {
	Kind EventKind
	Aux  int
}

// Page is the rendered page as read by the shared DOM text reader.
type Page struct {
	URL               string
	Title             string
	Text              string
	Truncated         bool
	TruncationReasons []string

	// Reported by the browser when it can; empty/zero means not reported.
	ContentType        string // document.contentType, e.g. application/pdf
	DocumentReadyState string
	BodyBytes          int64 // decoded size of the main document; 0 = unknown
}

// Session is one open fetch browser. Close is always called exactly once.
type Session interface {
	Events() <-chan Event
	Read(ctx context.Context) (Page, error)
	Close(ctx context.Context) error
}

// Opener starts a fetch browser loading url.
type Opener interface {
	Open(ctx context.Context, url string) (Session, error)
}
