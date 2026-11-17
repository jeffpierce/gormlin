package workexecution

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// conversationMissing reports whether err carries the parent conversation's
// deletion, which leaves the child's result no conversation to land in.
func conversationMissing(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing
}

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
	return ""
}
