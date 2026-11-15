package gitworktree

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type commandError struct {
	verb   string
	cause  error
	stderr string
}

func (e *commandError) Error() string {
	return fmt.Sprintf("git %s: %v: %s", e.verb, e.cause, e.stderr)
}
func (e *commandError) Unwrap() error { return e.cause }

type discoveryError struct {
	typed seam.TypedError
	cause error
}

func (e *discoveryError) Error() string   { return e.typed.Error() }
func (e *discoveryError) Unwrap() []error { return []error{e.typed, e.cause} }

func notRepository(err error) bool {
	var command *commandError
	var exit *exec.ExitError
	return errors.As(err, &command) && errors.As(command.cause, &exit) && exit.ExitCode() == 128 &&
		command.stderr == "fatal: not a git repository (or any of the parent directories): .git"
}

// A malformed or inaccessible .git marker is not proof of a non-repository.
// Check every ancestor conservatively even if Git stopped at a mount boundary.
func noRepositoryMarkers(dir string) error {
	path, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	for {
		marker := filepath.Join(path, ".git")
		if _, err = os.Lstat(marker); err == nil {
			return fmt.Errorf("repository marker exists at %q", marker)
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("cannot inspect repository marker %q: %w", marker, err)
		}
		parent := filepath.Dir(path)
		if parent == path {
			return nil
		}
		path = parent
	}
}

func discoveryFailure(dir, kind string, cause error) error {
	// Git output can name paths or user-controlled config. Redact it before
	// exposing the cause through the operator-facing typed refusal.
	safe, _ := diag.RedactOperatorSummary(strings.ReplaceAll(cause.Error(), "\n", " "))
	if len(safe) > 1024 {
		safe = safe[:1024]
		for !utf8.ValidString(safe) {
			safe = safe[:len(safe)-1]
		}
	}
	safeDir, _ := diag.RedactOperatorSummary(dir)
	typed := seam.TypedError{Code: Code, Phase: seam.PhaseValidation, Retryability: seam.RetryReconcileFirst,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry,
		Presentation:    seam.PresentationUserAction,
		Message:         fmt.Sprintf("Cannot determine Git isolation for workspace %q: %s", safeDir, safe),
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/gitworktree", Type: kind, Message: safe}}
	return &discoveryError{typed: typed, cause: cause}
}
