package computeruse

import "fmt"

// CapabilityUnavailableError reports that this build cannot create the native
// computer-use indicator on its current platform.
type CapabilityUnavailableError struct {
	Capability string
	Platform   string
}

func (e *CapabilityUnavailableError) Error() string {
	return fmt.Sprintf("%s is unavailable on %s", e.Capability, e.Platform)
}
