//go:build darwin

package cef

func (h *Host) validateNativeRetirement() error { return activeMainThread.Load().validateEngine(h) }
func (h *Host) markNativeRetired()              { activeMainThread.Load().markEngineRetired() }
func (h *Host) reopenPlatformAdmission()        {}
func (h *Host) retirePlatformObservers() <-chan struct{} {
	// Called at final application retirement, not a retryable startup failure.
	if loop := activeMainThread.Load(); loop != nil {
		return loop.watch.stopWork()
	}
	return nil
}
