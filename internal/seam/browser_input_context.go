package seam

import "context"

type browserInputContextKey struct{}

// WithBrowserInputContext carries the renderer context that qualified the
// native input target.
func WithBrowserInputContext(ctx context.Context, expected BrowserReadContext) context.Context {
	return context.WithValue(ctx, browserInputContextKey{}, expected)
}

// BrowserInputContext returns the expected renderer context if it is valid.
func BrowserInputContext(ctx context.Context) (BrowserReadContext, bool) {
	if ctx == nil {
		return BrowserReadContext{}, false
	}
	expected, ok := ctx.Value(browserInputContextKey{}).(BrowserReadContext)
	return expected, ok && expected.Valid()
}
