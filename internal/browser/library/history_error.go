package library

import "fmt"

// HistoryError names the failed storage step without forcing diagnostics to log
// arbitrary stored values (for example, time.ParseError includes its input).
type HistoryError struct {
	Stage string
	Cause error
}

func (e *HistoryError) Error() string { return fmt.Sprintf("browser history %s: %v", e.Stage, e.Cause) }
func (e *HistoryError) Unwrap() error { return e.Cause }

func historyError(stage string, err error) error {
	if err == nil {
		return nil
	}
	return &HistoryError{Stage: stage, Cause: err}
}
