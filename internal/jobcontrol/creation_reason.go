package jobcontrol

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func creationReason(err error, fallback string) string {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Code == seam.CodeProjectReadBoundaryUnavailable {
		return seam.CauseWindowsProjectReadUnavailable
	}
	return fallback
}
