// Package nativeui opens the running OS's own GUI file chooser on an explicit
// operator request, and returns nothing but the absolute path the operator
// chose. It is the "operator override" half of the 2026-09-21 ruling in
// contracts/catalog/provider-native-enrollment.v1.md: the host opens the picker,
// so no surface asks anyone to type a path and no page supplies, echoes or
// reconstructs one.
//
// The picker is a read. It selects nothing on the operator's behalf, creates and
// changes no filesystem state, launches nothing, and pins nothing: being picked
// qualifies nothing on its own. A refusal carries one value from the closed
// refusal vocabulary (seam.RefusalCause), never free text from the platform.
package nativeui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf16"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxPathUTF16 bounds a path the dialog may hand back, in UTF-16 code units,
// which is the unit Windows itself bounds.
const maxPathUTF16 = 32767

var (
	// ErrUnsupported is the typed unsupported-platform result: this OS build has
	// no native picker, so the capability is absent rather than failing.
	ErrUnsupported = errors.New("nativeui: this platform has no native file picker")
	// ErrInvalidOwner means there is no live Gormlin window to own the modal
	// dialog, so opening one would produce an unowned window.
	ErrInvalidOwner = errors.New("nativeui: file picker requires a Gormlin window owner")
	// ErrUnknownPurpose means the caller named a purpose this host does not
	// define. The purpose vocabulary is closed and host-owned.
	ErrUnknownPurpose = errors.New("nativeui: unknown file picker purpose")
	// ErrInvalidSelection means the dialog returned something this host will not
	// report as a chosen file.
	ErrInvalidSelection = errors.New("nativeui: file picker returned an invalid file path")
)

// Purpose is the closed set of things this host will open a picker for. It
// decides the dialog's title and type filter, so no caller supplies either.
type Purpose string

// PurposeCodexExecutable is the Codex executable override of
// provider-native-enrollment.v1.md.
const PurposeCodexExecutable Purpose = "codex-executable"

// Valid reports whether p is a registered purpose.
func (p Purpose) Valid() bool { return p == PurposeCodexExecutable }

// title is the dialog's own caption. It states what to choose and makes no claim
// about what the host will do with it.
func (p Purpose) title() string {
	if p == PurposeCodexExecutable {
		return "Choose the Codex program"
	}
	return "Choose a program"
}

// filterSpec is one named file-type filter for the dialog.
type filterSpec struct {
	Name string
	Spec string
}

// filters is the type filter for this purpose, most specific first, with an
// all-files entry last so an unusual install is still reachable.
func (p Purpose) filters() []filterSpec {
	if p == PurposeCodexExecutable {
		return []filterSpec{
			{Name: "Programs and launchers", Spec: "*.exe;*.cmd;*.bat;*.ps1;*.js"},
			{Name: "All files", Spec: "*.*"},
		}
	}
	return []filterSpec{{Name: "All files", Spec: "*.*"}}
}

// Request is one picker opening. Initial is a host-resolved starting directory;
// it is never page input, and an unusable value falls back to the default for
// the purpose rather than refusing.
type Request struct {
	Purpose Purpose
	Initial string
}

// Selection is what the operator did. Cancelled is an ordinary outcome, not a
// failure: it is never logged or reported as one.
type Selection struct {
	Path      string
	Cancelled bool
}

// PickError is a refusal classified by the closed refusal vocabulary. The
// wrapped platform error stays available for the host log; Cause is what a
// surface renders as one glyph+word.
type PickError struct {
	Op    string
	Cause seam.RefusalCause
	Err   error
}

func (e *PickError) Error() string {
	if e == nil {
		return "nativeui: file picker refused"
	}
	message := "nativeui: file picker " + e.Op
	if e.Err != nil {
		return message + ": " + e.Err.Error()
	}
	return message
}

func (e *PickError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// RefusalCause is the closed classification of this refusal.
func (e *PickError) RefusalCause() seam.RefusalCause {
	if e == nil {
		return seam.RefusalUnclassified
	}
	return e.Cause.Wire()
}

func pickError(op string, cause seam.RefusalCause, err error) *PickError {
	return &PickError{Op: op, Cause: cause, Err: err}
}

// CauseOf is what a bridge handler calls to classify any error from this
// package. An unclassified error reports internal-error rather than silence, so
// a surface always has one word for the refusal.
func CauseOf(err error) seam.RefusalCause {
	if err == nil {
		return seam.RefusalUnclassified
	}
	var typed *PickError
	if errors.As(err, &typed) {
		if cause := typed.RefusalCause(); cause != seam.RefusalUnclassified {
			return cause
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return seam.RefusalDeadlineExceeded
	}
	if errors.Is(err, context.Canceled) {
		return seam.RefusalCancelled
	}
	return seam.RefusalInternalError
}

// contextCause maps an already expired context onto the closed vocabulary before
// any dialog is created.
func contextCause(ctx context.Context) error {
	if ctx == nil {
		return pickError("open", seam.RefusalMissingCoordinates, errors.New("nativeui: no context"))
	}
	switch err := ctx.Err(); {
	case err == nil:
		return nil
	case errors.Is(err, context.DeadlineExceeded):
		return pickError("open", seam.RefusalDeadlineExceeded, err)
	default:
		return pickError("open", seam.RefusalCancelled, err)
	}
}

// validateChosen accepts only an absolute, bounded, existing regular file. A
// symlink is refused here because the launcher's own rules refuse one later, and
// reporting a path enrollment would reject is worse than reporting nothing.
func validateChosen(path string) (string, error) {
	if path == "" || !filepath.IsAbs(path) || !boundedPath(path) {
		return "", pickError("select", seam.RefusalTargetNotFound, ErrInvalidSelection)
	}
	clean := filepath.Clean(path)
	info, err := os.Lstat(clean)
	if err != nil || !info.Mode().IsRegular() {
		return "", pickError("select", seam.RefusalTargetNotFound, ErrInvalidSelection)
	}
	return clean, nil
}

func validateChosenForPurpose(path string, purpose Purpose) (string, error) {
	if runtime.GOOS == "darwin" && purpose == PurposeCodexExecutable && strings.EqualFold(filepath.Ext(filepath.Clean(path)), ".app") {
		if path == "" || !filepath.IsAbs(path) || !boundedPath(path) {
			return "", pickError("select", seam.RefusalTargetNotFound, ErrInvalidSelection)
		}
		info, err := os.Stat(path)
		if err == nil && info.IsDir() {
			return filepath.Clean(path), nil
		}
	}
	return validateChosen(path)
}

// validInitialDirectory reports whether this host-resolved starting directory
// exists. It is advisory only: an unusable value changes nothing but where the
// dialog opens.
func validInitialDirectory(path string) bool {
	if path == "" || !filepath.IsAbs(path) || !boundedPath(path) {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// defaultInitialDirectory is where this host opens the dialog when the caller
// offered nothing usable.
func defaultInitialDirectory(purpose Purpose) string {
	candidates := make([]string, 0, 4)
	if runtime.GOOS == "darwin" && purpose == PurposeCodexExecutable {
		if info, err := os.Stat("/Applications/Codex.app"); err == nil && info.IsDir() {
			candidates = append(candidates, "/Applications")
		}
		candidates = append(candidates, "/opt/homebrew/bin")
	}
	if purpose == PurposeCodexExecutable {
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			candidates = append(candidates, filepath.Join(local, "Programs"))
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, home)
	}
	for _, candidate := range candidates {
		if validInitialDirectory(candidate) {
			return candidate
		}
	}
	return ""
}

func boundedPath(path string) bool {
	return len(utf16.Encode([]rune(path))) <= maxPathUTF16
}
