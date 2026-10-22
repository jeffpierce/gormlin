package workexecution

import "errors"

// stageError adds a constant operation stage while preserving errors.As and
// errors.Is traversal to the underlying authority error.
type stageError struct {
	stage string
	err   error
}

func (e stageError) Error() string { return e.stage + ": " + e.err.Error() }
func (e stageError) Unwrap() error { return e.err }

func at(stage string, err error) error {
	if err == nil {
		return nil
	}
	return stageError{stage: stage, err: err}
}

func errorStage(err error) string {
	var staged stageError
	if errors.As(err, &staged) {
		return staged.stage
	}
	return "unknown"
}
