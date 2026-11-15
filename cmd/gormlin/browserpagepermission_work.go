package main

import cef "github.com/jeffpierce/gormlin/internal/browser/cef"

func (b *browserWiring) pagePermissionHost() *cef.Host {
	b.pageAccess.workMu.Lock()
	defer b.pageAccess.workMu.Unlock()
	return b.pageAccess.workHost
}

// The returned channel witnesses actual return, after unsubscribe and the
// final native readback/logging. Cancellation is only a request to stop.
func (b *browserWiring) stopPagePermissionWork() <-chan struct{} {
	if host := b.pagePermissionHost(); host != nil && host.PagePermissionEffectsRetired() {
		b.retirePagePermissionRecoveryOwners()
	}
	b.pageAccess.workMu.Lock()
	stop, done := b.pageAccess.workStop, b.pageAccess.workDone
	b.pageAccess.workMu.Unlock()
	if stop != nil {
		stop()
	}
	if done != nil {
		return done
	}
	closed := make(chan struct{})
	close(closed)
	return closed
}

// Native phase 3 is an actual ownership witness. It retires recovery records,
// not saved configuration or secure rules (E owns exact-generation clearing).
func (b *browserWiring) retirePagePermissionRecoveryOwners() {
	b.pageAccess.operationMu.Lock()
	clear(b.pageAccess.operations)
	b.pageAccess.operationMu.Unlock()
	b.projectPagePermissionOperations()
}
