package dag

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// admissionGuard refuses one start that could create a second child or
// worktree for a task whose first start is still running or could not be
// confirmed. That refusal is the only thing kept: a duplicate child is paid
// work done twice, and starting is never retried blindly. Nobody can act on it,
// so it is not a user-facing hold. It is logged where it is decided, with its
// cause and effect, and returned as a transient typed cause (never a request
// for the person to check or reconcile anything).
func admissionGuard(log *slog.Logger, typ, msg string, attrs ...any) error {
	if log == nil {
		log = slog.Default()
	}
	log.Warn("DAG admission guard stopped a second start", append([]any{"module", "dag", "cause", typ, "effect", msg + " The original start is untouched."}, attrs...)...)
	return admissionGuardError(typ, msg)
}

func admissionGuardError(typ, msg string) error {
	return seam.TypedError{Code: seam.CodeDAGHeld, Phase: seam.PhaseValidation, Retryability: seam.RetryNever,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationTransient,
		Message: msg, UnderlyingCause: seam.UnderlyingCause{Source: "internal/dag", Type: typ}}
}
