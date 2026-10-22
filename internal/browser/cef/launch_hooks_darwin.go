//go:build darwin

package cef

import "sync"

var applicationCreated struct {
	mu    sync.Mutex
	hooks []func()
}

// OnMacApplicationCreated registers fn to run on the process main thread right
// after RunMainThread creates NSApp, before CEF initialization finishes
// launching it. AppKit services macOS requires before launch completes (the
// notification-click delegate) register here. Call it before RunMainThread.
func OnMacApplicationCreated(fn func()) {
	if fn == nil {
		return
	}
	applicationCreated.mu.Lock()
	applicationCreated.hooks = append(applicationCreated.hooks, fn)
	applicationCreated.mu.Unlock()
}

func runApplicationCreatedHooks() {
	applicationCreated.mu.Lock()
	hooks := applicationCreated.hooks
	applicationCreated.hooks = nil
	applicationCreated.mu.Unlock()
	for _, hook := range hooks {
		hook()
	}
}
