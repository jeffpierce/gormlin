package cef

import (
	"context"
	"log/slog"
)

// A whole-page extraction (read_page text or elements in the visible or a
// headless browser, and fetch_page) is one walk plus a chunk pull per 131,072
// UTF-16 units, each a native evaluation
// with three receipts (cef.read.reserved, cef.read.dispatched, cef.read.reply).
// At INFO an 8 MiB read logged about 210 lines for one tool call. The caller
// that owns the whole read marks its context, and those per-evaluation
// receipts log at DEBUG; the read's INFO comes from that caller, and a
// refused dispatch or an error reply keeps INFO.

type quietReadReceiptsKey struct{}

// WithQuietReadReceipts marks the native reads made with ctx as parts of one
// larger read whose owner logs it.
func WithQuietReadReceipts(ctx context.Context) context.Context {
	return context.WithValue(ctx, quietReadReceiptsKey{}, true)
}

// QuietReadReceipts reports whether ctx was marked by WithQuietReadReceipts.
func QuietReadReceipts(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	quiet, _ := ctx.Value(quietReadReceiptsKey{}).(bool)
	return quiet
}

// readReceiptLevel is the level of one per-evaluation receipt: DEBUG inside a
// marked read unless this step failed, INFO otherwise.
func readReceiptLevel(quiet, failed bool) slog.Level {
	if quiet && !failed {
		return slog.LevelDebug
	}
	return slog.LevelInfo
}
