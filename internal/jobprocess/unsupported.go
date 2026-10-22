//go:build !windows && !unix

package jobprocess

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (l *Launcher) Start(ctx context.Context, _ seam.JobProcessSpec, _ seam.JobOutputSink) (seam.JobProcess, error) {
	if err := ctx.Err(); err != nil {
		return nil, failure("before_creation", err)
	}
	return nil, failure("containment_unsupported", errors.New("no qualified process adapter for this operating system"))
}
