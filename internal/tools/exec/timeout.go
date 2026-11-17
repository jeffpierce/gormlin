package exec

import "fmt"

// normalizeForegroundTimeout checks the agent's timeout_seconds. A command has
// no time limit unless the agent sets one: it runs until it finishes, is moved
// to the background, or is stopped by the person or the parent agent.
func normalizeForegroundTimeout(p Params) (Params, error) {
	if p.TimeoutSeconds < 0 {
		return Params{}, fmt.Errorf("exec: timeout_seconds must be zero or positive")
	}
	return p, nil
}
