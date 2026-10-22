package exec

import "fmt"

const defaultForegroundTimeoutSeconds = 30

// normalizeForegroundTimeout applies the documented exec-family default. A
// background job remains explicitly unbounded and does not inherit it.
func normalizeForegroundTimeout(p Params) (Params, error) {
	if p.TimeoutSeconds < 0 {
		return Params{}, fmt.Errorf("exec: timeout_seconds must be zero or positive")
	}
	if !p.Background && p.TimeoutSeconds == 0 {
		p.TimeoutSeconds = defaultForegroundTimeoutSeconds
	}
	return p, nil
}
