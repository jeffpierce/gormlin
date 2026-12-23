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

// A page that replaces itself between two keys gets none of the rest.
func TestKeyIsNotSentToTheNextDocument(t *testing.T) {
	host := &Host{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	measured := ReadContext{BrowserID: 7, FrameID: "frame", RendererID: "renderer", ContextID: "1"}
	next := measured
	next.ContextID = "2"
	ctx := seam.WithBrowserInputContext(context.Background(), measured)
	cause := func() string {
		err := host.sendUnobservedInput(ctx, 3, "key", func(_ context.Context, send func() error) error { return send() }, func() error {
			t.Error("the key was sent")
			return nil
		})
		var refused *inputDeliveryError
		if !errors.As(err, &refused) || refused.RefusalCode() != "input_document_changed" {
			t.Fatalf("err = %v, want input_document_changed", err)
		}
		return refused.cause
	}
	host.noteShownDocument(3, 1, measured)
	// No native tab here, so the measured document gets past the first check only.
	if got := cause(); got != "native_main_frame_changed" {
		t.Fatalf("measured document still shown: cause = %s", got)
	}
	host.noteShownDocument(3, 2, measured)
	if got := cause(); got != "renderer_document_changed" {
		t.Fatalf("measured document released: cause = %s", got)
	}
	host.noteShownDocument(3, 1, next)
	host.noteShownDocument(3, 2, measured) // a late release changes nothing
	if got := cause(); got != "renderer_document_changed" || host.reads.shown[3] != next {
		t.Fatalf("next document shown: cause = %s, shown = %v", got, host.reads.shown[3])
	}
}
