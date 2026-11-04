package main

import (
	"context"
	"errors"
)

// Shutdown fences tab reconciliation before the CEF close callbacks begin.
// Native BeforeClose events during process teardown must not rewrite the
// durable Browser session as an empty set of tabs.
func (b *browserWiring) Shutdown(ctx context.Context) error {
	b.mu.Lock()
	b.shuttingDown = true
	b.mu.Unlock()
	if b.stopFanout != nil {
		b.stopFanout()
	}
	var flushErr error
	if b.libraryStore != nil {
		flushErr = b.libraryStore.FlushTabs()
	}
	b.secure.sessionMu.Lock()
	b.saveSecureCookies(ctx, "shutdown") // a live sealed session only, while the CEF host still runs
	b.secure.sessionMu.Unlock()
	return errors.Join(flushErr, b.sh.ShutdownCEFChild(ctx))
}
