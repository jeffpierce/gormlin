package bridge

import (
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// typedCode extracts a seam.Code from err when it carries or wraps a
// seam.TypedError (value or pointer), otherwise returns fallback.
func typedCode(err error, fallback seam.Code) seam.Code {
	var jobError interface{ JobErrorCode() seam.Code }
	if errors.As(err, &jobError) {
		return jobError.JobErrorCode()
	}
	var v seam.TypedError
	if errors.As(err, &v) {
		return v.Code
	}
	var p *seam.TypedError
	if errors.As(err, &p) {
		return p.Code
	}
	return fallback
}
