package goals

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// refuse builds the typed refusal of a caller's goal command: the command's own
// fields were invalid, or a state rule or unknown goal id turned it away. The
// text goes back to the caller, who shows it; it is not a host fault, so
// logApply records it at Info. Host faults (store read or write failures,
// unexpected errors) stay plain errors and are logged as warnings.
func refuse(code seam.Code, format string, args ...any) error {
	return seam.TypedError{Code: code, Phase: seam.PhaseValidation, Retryability: seam.RetryNever,
		Fallback: seam.FallbackNotApplicable, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationUserAction, Message: fmt.Sprintf(format, args...)}
}

// isRefusal reports whether err is a typed refusal of the caller's command.
func isRefusal(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed)
}
