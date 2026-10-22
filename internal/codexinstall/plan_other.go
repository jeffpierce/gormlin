//go:build !windows && !unix

package codexinstall

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func defaultPlan(seam.OpaqueID) (seam.JobProcessSpec, string, error) {
	return seam.JobProcessSpec{}, "", errUnsupportedOS
}
