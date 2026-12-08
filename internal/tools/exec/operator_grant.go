package exec

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/tools"
)

func operatorGrantBeforeLaunch(ctx context.Context) func(context.Context) error {
	e := tools.ExecutionContextFrom(ctx)
	if e.OperatorGrant == nil && e.RecheckActionPermission == nil {
		return nil
	}
	// Carry only the host's grant/checks onto the job's own launch lifetime.
	// The tool context can already be cancelled after background admission.
	launchExecution := tools.ExecutionContext{
		OperatorGrant: e.OperatorGrant.Clone(), CheckOperatorGrant: e.CheckOperatorGrant,
		RecheckActionPermission: e.RecheckActionPermission,
	}
	return func(launchCtx context.Context) error {
		return tools.CheckExecutionOperatorGrant(tools.WithExecutionContext(launchCtx, launchExecution))
	}
}
