package teams

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const validationCode seam.Code = "ERR-TEAMS-VALIDATION"

// validationError marks a refusal that happened before Teams admission. The
// bridge can safely let the page correct and issue a new command for these;
// storage, timeout, and post-admission failures deliberately do not use it.
type validationError struct{ cause error }

func (e validationError) Error() string           { return e.cause.Error() }
func (e validationError) Unwrap() error           { return e.cause }
func (e validationError) JobErrorCode() seam.Code { return validationCode }

func preAdmission(cause error) error {
	if cause == nil {
		return nil
	}
	return validationError{cause: cause}
}

func isPreAdmission(cause error) bool {
	return errors.Is(cause, ErrInvalidChannel) || errors.Is(cause, ErrMissingTarget) ||
		errors.Is(cause, ErrBodyTooLarge) || errors.Is(cause, ErrNoRecipients) ||
		errors.Is(cause, ErrMemberMissing) || errors.Is(cause, ErrTargetUnavailable) ||
		errors.Is(cause, ErrCommandConflict) || errors.Is(cause, ErrChannelMissing) ||
		errors.Is(cause, ErrChannelArchived) || errors.Is(cause, ErrChannelRevision) ||
		errors.Is(cause, ErrStaleChannel)
}
