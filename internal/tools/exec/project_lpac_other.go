//go:build !windows

package exec

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func (t *Tool) checkWindowsProjectRoute(context.Context, tools.ExecutionContext) error {
	return sandbox.ErrNoMechanism
}

func (t *Tool) prepareWindowsProject(context.Context, tools.ExecutionContext, string, string, *seam.JobProcessSpec) (func(), error) {
	return nil, sandbox.ErrNoMechanism
}
