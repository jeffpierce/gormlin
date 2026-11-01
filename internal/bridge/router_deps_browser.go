package bridge

import (
	"context"
)

// StageRectHandler consumes decoded rect events. The join wires this to the
// shell's SetBrowserBounds; a nil handler drops events with a debug log.
type StageRectHandler func(StageRectEvent)

// WindowControlHandler executes one window-chrome action against the live
// shell window and reports the state Windows actually settled into
// afterward (mirroring internal/shell's WindowState string values, e.g.
// "minimized"/"maximized"/"normal"/"closed"/"hidden"/"failed"/"unavailable"/"unsupported", without this package
// importing that type). A nil handler is a valid, unwired state -- the join
// composes it in cmd/gormlin/window.go -- and is reported to the page as a
// route-unavailable refusal, not a panic.
type WindowControlHandler func(action string) (observed string, err error)

type BrowserControlHandler func(context.Context, BrowserControlEvent) (BrowserControlResult, error)
