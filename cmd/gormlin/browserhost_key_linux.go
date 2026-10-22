//go:build linux

package main

import (
	"context"

	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

// Key uses CEF's native text sequence and the Linux server's Enter key identity.
// The host applies the current renderer and input-ownership guards at dispatch.
func (a *cefBrowserHost) Key(ctx context.Context, event browsertools.KeyEvent) error {
	return a.host.TextKeyContext(ctx, a.currentHandle(ctx), event.Character, event.IsEnter)
}
