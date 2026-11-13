//go:build windows || darwin || linux

package cef

import "sync"

// activeHost is the process-wide Host instance goCefEvent and
// goCefSchedulePump dispatch into. The shim's C ABI carries no per-call
// context pointer, only a browser `handle`, so there is no way for a C
// callback to name which Host instance it belongs to. This is fine for
// Gormlin's actual shape: exactly one CEF host runs per process (CEF
// subprocesses re-exec and exit before this package's Start is ever
// reached). Start stores itself here; Shutdown clears it. Guarded by
// activeHostMu because Start/Shutdown (Go-goroutine callers) race against
// arbitrary CEF-internal threads calling into goCefEvent/goCefSchedulePump
// at any time up to shim_shutdown's return.
var (
	activeHostMu sync.RWMutex
	activeHost   *Host
)

func setActiveHost(h *Host) {
	activeHostMu.Lock()
	activeHost = h
	activeHostMu.Unlock()
}

func clearActiveHost(h *Host) {
	activeHostMu.Lock()
	if activeHost == h {
		activeHost = nil
	}
	activeHostMu.Unlock()
}

func getActiveHost() *Host {
	activeHostMu.RLock()
	defer activeHostMu.RUnlock()
	return activeHost
}
