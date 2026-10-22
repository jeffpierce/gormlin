package palace

// backup_errors.go — the typed error vocabulary contracts/catalog/
// palace-backup.v1.md's "Receipts, replay and failure" section names, in one
// place so every backup file constructs the same shapes.

import (
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// backupError is the one typed error every backup, restore, rehearse, list and
// verify refusal is built from, through the wrappers below. Ruling 72 fills
// CauseType here, from backup_error_cause.go's table, for the same reason
// graphError and projectionError do: the stage knows which refusal happened, and
// no boundary composes it.
func backupError(code seam.Code, phase seam.Phase, retry seam.Retryability, message, cause string) error {
	return seam.TypedError{Code: code, Phase: phase, Retryability: retry, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: message,
		CauseType:       backupRefusalCause(code, phase, cause),
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/palace", Type: cause, Message: cause}}
}

func backupProtocolError(message string) error {
	return backupError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, message, "backup_protocol_unqualified")
}

func backupUnreadableError(message string) error {
	return backupError(seam.CodeRouteUnavailable, seam.PhaseValidation, seam.RetryReconcileFirst, message, "backup_artifact_unreadable")
}

func backupUndecodableError() error {
	return backupError(seam.CodeRouteUnavailable, seam.PhaseValidation, seam.RetryNever,
		"The Palace backup artifact will not decode.", "backup_artifact_undecodable")
}

func backupIdentityError() error {
	return backupError(seam.CodeRouteUnavailable, seam.PhaseValidation, seam.RetryNever,
		"The Palace backup artifact's snapshot identity does not match its database name.", "backup_identity_mismatch")
}

func backupTargetError(message string) error {
	return backupError(seam.CodeRouteUnavailable, seam.PhaseValidation, seam.RetryNever, message, "backup_target_unusable")
}

func backupBoundError() error {
	return backupError(seam.CodeRouteUnavailable, seam.PhaseValidation, seam.RetryNever,
		"The Palace backup artifact exceeds its 512 MiB bound.", "backup_bound_exceeded")
}

func backupUnavailableError(_ error) error {
	return backupError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryReconcileFirst,
		"The named Palace database is unavailable.", "backup_artifact_unreadable")
}

func backupGenerationExpectedError() error {
	return backupError(seam.CodeGenerationStale, seam.PhaseCommit, seam.RetryReconcileFirst,
		"The expected Palace generation no longer matches the current one.", "backup_generation_moved")
}

func backupGenerationMovedError() error {
	return backupError(seam.CodeGenerationStale, seam.PhaseCommit, seam.RetryReconcileFirst,
		"The Palace database moved under the backup read; retries exhausted.", "backup_generation_moved")
}

func backupUncatalogedError(database string) error {
	return backupError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever,
		fmt.Sprintf("Palace database %q is not catalogued; restore never creates one.", database), "backup_database_not_catalogued")
}

func backupConflictError(message string) error {
	return backupError(seam.CodeCommitConflict, seam.PhaseCommit, seam.RetryReconcileFirst, message, "backup_commit_conflict")
}

func backupSetNotFoundError(setID string) error {
	return backupError(seam.CodeRouteUnavailable, seam.PhaseValidation, seam.RetryNever,
		fmt.Sprintf("No recorded Palace backup set %q.", setID), "backup_artifact_unreadable")
}

// causeOf recovers the UnderlyingCause.Type from a backup error, for a
// caller that needs to fold it into a verify or receipt outcome.
func causeOf(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return typed.UnderlyingCause.Type
	}
	return "backup_error"
}
