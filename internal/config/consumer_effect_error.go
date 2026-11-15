package config

// NonBlockingConsumerError reports a failed local effect whose previous
// implementation remains usable. The saved configuration stays readable;
// apply receipts and consumer records still report the actual failure.
type NonBlockingConsumerError struct{ Err error }

func (e *NonBlockingConsumerError) Error() string { return e.Err.Error() }
func (e *NonBlockingConsumerError) Unwrap() error { return e.Err }

func onlyNonBlockingConsumerErrors(err error) bool {
	if err == nil {
		return false
	}
	if _, ok := err.(*NonBlockingConsumerError); ok {
		return true
	}
	if _, ok := err.(*palaceProfileEffectError); ok {
		return true // Explicit unavailable status; only this Palace effect is isolated.
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		children := joined.Unwrap()
		if len(children) == 0 {
			return false
		}
		for _, child := range children {
			if !onlyNonBlockingConsumerErrors(child) {
				return false
			}
		}
		return true
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		return onlyNonBlockingConsumerErrors(wrapped.Unwrap())
	}
	return false
}
