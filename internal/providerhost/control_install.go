package providerhost

// InstallControlOnce records success only. A failed installation remains
// retryable through the same live provider authority.
func (r *Resources) InstallControlOnce() error {
	if r == nil || r.Activation == nil {
		return resourceError("provider_control_unavailable")
	}
	r.controlMu.Lock()
	defer r.controlMu.Unlock()
	if r.controlInstalled {
		return nil
	}
	if err := r.Activation.InstallControl(); err != nil {
		return err
	}
	r.controlInstalled = true
	return nil
}
