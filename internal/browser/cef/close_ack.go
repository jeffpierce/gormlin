//go:build windows || darwin || linux

package cef

// Close waiter bookkeeping is split from pump.go so the lifecycle code stays
// below the repository's per-file size limit.

func (h *Host) registerCloseWaiter(handle Handle, wait chan struct{}) bool {
	h.mu.Lock()
	if _, closed := h.closedAcks[handle]; closed {
		h.mu.Unlock()
		h.log.Info("cef.close.ack_reused", "module", moduleBrowser,
			"receipt", true, "handle", handle)
		return false
	}
	h.closeWaiters[handle] = append(h.closeWaiters[handle], wait)
	h.mu.Unlock()
	return true
}

func (h *Host) removeCloseWaiter(handle Handle, wait chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	waiters := h.closeWaiters[handle]
	for i, candidate := range waiters {
		if candidate != wait {
			continue
		}
		copy(waiters[i:], waiters[i+1:])
		waiters = waiters[:len(waiters)-1]
		if len(waiters) == 0 {
			delete(h.closeWaiters, handle)
		} else {
			h.closeWaiters[handle] = waiters
		}
		return
	}
}
