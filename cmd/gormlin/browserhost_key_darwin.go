//go:build darwin

package main

import (
	"context"

	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

// Key types one character or presses Return through Chromium's own key
// handler; CEF's send_key_event never reaches a macOS page.
func (a *cefBrowserHost) Key(ctx context.Context, event browsertools.KeyEvent) error {
	return a.host.TextKeyContext(ctx, a.currentHandle(ctx), event.Character, event.IsEnter)
}
