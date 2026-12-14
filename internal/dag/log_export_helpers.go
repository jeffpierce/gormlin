package dag

import (
	"errors"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func logExportCause(err error) string {
	var e seam.TypedError
	if errors.As(err, &e) && strings.HasPrefix(e.UnderlyingCause.Type, "log_export_") {
		return e.UnderlyingCause.Type
	}
	return diagnosticCause(err)
}
