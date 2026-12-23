package webfetch

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// loadedDocument is what the last load event said and which document it was for.
type loadedDocument struct {
	status   int
	document seam.BrowserReadContext // zero when it could not be named
}

// observe applies one event. A load event carries a status but no document, so
// the document is named at once, before a navigation can replace it.
func (o *outcome) observe(ctx context.Context, s Session, ev Event) *failure {
	if f := o.apply(ev); f != nil {
		return f
	}
	if ev.Kind != EventLoadEnd {
		return nil
	}
	readCtx, cancel := context.WithTimeout(ctx, renderWait)
	defer cancel()
	// The document of a load event is complete. One that is not has already
	// taken its place, and the status is not its own.
	if page, err := s.Read(readCtx); err == nil && page.DocumentReadyState == "complete" {
		o.loaded.document = page.Document
	}
	return nil
}

// resolveStatus gives the result the load event's status only when that event
// was for the document the text came from.
func (o *outcome) resolveStatus(read seam.BrowserReadContext) {
	o.httpStatus = 0
	switch {
	case o.loads == 0:
		o.statusSource = "unknown_no_load_event"
	case !o.loaded.document.Valid():
		o.statusSource = "unknown_loaded_document_not_identified"
	case o.loaded.document != read:
		o.statusSource = "unknown_document_replaced_after_load"
	default:
		o.httpStatus, o.statusSource = o.loaded.status, "load_event"
	}
}
