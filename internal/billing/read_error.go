package billing

// ReadError identifies a local projection phase without exposing configuration,
// SQL parameters or provider bodies. The original cause remains unwrap-able.
type ReadError struct {
	Phase string
	Cause error
}

func (e *ReadError) Error() string            { return "billing read unavailable: " + e.Phase }
func (e *ReadError) BillingReadPhase() string { return e.Phase }
func (e *ReadError) Unwrap() error            { return e.Cause }
