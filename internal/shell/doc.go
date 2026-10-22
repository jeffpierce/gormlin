// Package shell is the operator-facing CEF Views host. CEF owns the one
// top-level window, its shell BrowserView, and the separate Browser-tab view.
// The shell view implements seam.PageChannel through the CEF message bridge;
// Browser-page content has its own request context and no shell bridge.
// Window actions, focus, and taskbar state read back from the CEF-owned native
// window. This package does not create another native window or engine pump.
package shell
