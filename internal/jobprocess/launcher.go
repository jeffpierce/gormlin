// Package jobprocess owns contained command processes, never durable job state.
package jobprocess

import (
	"errors"
	"log/slog"
	"syscall"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type Launcher struct {
	log          *slog.Logger
	guardLogPath string
	guard        *guardClient
}

type Options struct{ GuardLogPath string }

func NewWithLogger(log *slog.Logger) *Launcher {
	return NewWithOptions(log, Options{})
}

func NewWithOptions(log *slog.Logger, options Options) *Launcher {
	if log == nil {
		log = slog.Default()
	}
	return &Launcher{log: log, guardLogPath: options.GuardLogPath, guard: newGuardClient(options.GuardLogPath, log)}
}

func (l *Launcher) registerGroup(pgid int) (func(), bool) {
	if l.guard != nil {
		if err := l.guard.add(pgid); err == nil {
			return func() { l.guard.del(pgid) }, true
		} else {
			l.log.Warn("job crash containment unavailable", "module", "jobs", "pgid", pgid, "cause", err.Error(), "effect", "job runs without crash containment")
		}
	}
	// No guard client exists only where the platform has none (Windows uses a job object).
	return func() {}, false
}

// Error retains the underlying OS error without printing command or env bodies.
type Error struct {
	Stage string
	Cause error
}

// Error names the stage and, for a native refusal, the system's own text for
// its code, so a recorded job cause says why the launch failed.
func (e *Error) Error() string {
	text := "job process " + e.Stage + " failed"
	var number syscall.Errno
	if errors.As(e.Cause, &number) && number != 0 {
		text += ": " + number.Error()
	}
	return text
}

func (e *Error) Unwrap() error                { return e.Cause }
func (e *Error) ProcessFailureStage() string  { return e.Stage }
func failure(stage string, cause error) error { return &Error{stage, cause} }

func errorFields(err error) []any {
	var number syscall.Errno
	var detail *Error
	fields := []any{"error", err.Error()}
	if errors.As(err, &detail) {
		fields = append(fields, "stage", detail.Stage)
	}
	if errors.As(err, &number) {
		fields = append(fields, "os_error", uint64(number))
	}
	return fields
}

var _ seam.JobProcessLauncher = (*Launcher)(nil)
