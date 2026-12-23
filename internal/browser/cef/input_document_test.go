//go:build windows || darwin || linux

package cef

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A page that replaces itself between two keys gets none of the rest, also
// while the only sign of it is the start of the navigation.
func TestKeyIsNotSentToTheNextDocument(t *testing.T) {
	host := &Host{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	measured := ReadContext{BrowserID: 7, FrameID: "frame", RendererID: "renderer", ContextID: "1"}
	next := measured
	next.ContextID = "2"
	want := func(when string, target ReadContext, cause string) {
		t.Helper()
		ctx := seam.WithBrowserInputContext(context.Background(), target)
		err := host.sendUnobservedInput(ctx, 3, "key", func(_ context.Context, send func() error) error { return send() }, func() error {
			t.Error("the key was sent")
			return nil
		})
		var refused *inputDeliveryError
		if !errors.As(err, &refused) || refused.RefusalCode() != "input_document_changed" || refused.cause != cause {
			t.Fatalf("%s: err = %v, want input_document_changed, cause %s", when, err, cause)
		}
	}
	// No native tab here, so a key that may go stops at the last check instead.
	const mayGo = "native_main_frame_changed"
	host.noteShownDocument(3, 1, measured)
	want("measured document shown", measured, mayGo)

	host.noteMainNavigation(3, true)
	want("navigation started", measured, "main_frame_navigation_started")
	host.reads.show(3, measured) // the old page still answers a read
	want("read during the navigation", measured, "main_frame_navigation_started")
	host.noteDocumentReplaced(3)
	want("new document, not named yet", measured, "measured_document_not_shown")
	host.noteShownDocument(3, 1, next)
	host.noteShownDocument(3, 2, measured) // a late release changes nothing
	want("new document named", measured, "measured_document_not_shown")
	want("typing in the new document", next, mayGo)

	// A download or a 204: the running action stops, the next one may type.
	host.noteMainNavigation(3, true)
	host.noteMainNavigation(3, false)
	want("navigation ended without a document", next, "measured_document_not_shown")
	host.reads.show(3, next)
	want("measured again", next, mayGo)

	host.noteShownDocument(3, 2, next)
	want("document released", next, "measured_document_not_shown")
}
