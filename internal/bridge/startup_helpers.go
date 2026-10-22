package bridge

import "fmt"

func validateNormalDeps(d Deps) error {
	switch {
	case d.Authority == nil:
		return fmt.Errorf("bridge: normal authority is required")
	case d.Store == nil:
		return fmt.Errorf("bridge: normal store is required")
	case d.Config == nil:
		return fmt.Errorf("bridge: normal config is required")
	case d.Conversations == nil:
		return fmt.Errorf("bridge: normal conversations are required")
	case d.Journal == nil:
		return fmt.Errorf("bridge: normal journal is required")
	case d.Endpoint == nil:
		return fmt.Errorf("bridge: normal endpoint is required")
	case d.Lanes == nil:
		return fmt.Errorf("bridge: normal lanes are required")
	default:
		return nil
	}
}
