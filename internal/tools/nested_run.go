package tools

import (
	"context"
	"sync"
)

// runNested runs one step of a composite tool (a browser batch) through Run,
// so the step meets the role, tier, permission rules and handler checks of a
// single call under its own action name, and ends in its own unit event.
//
// The composite's own host call is already admitted and still running. A step
// therefore never enters again, and an Ask parks that call instead of waiting
// for it to drain, as authorizeNestedAction does. Run gives control back on a
// Stop while a handler may still be working; runNested waits for the step's
// handler, so the outer call stays counted until the step's last effect.
func (r *Registry) runNested(ctx context.Context, call ToolCall) (ToolResult, error) {
	execution := ExecutionContextFrom(ctx)
	var settled chan struct{}
	if enter, park := execution.EnterTool, execution.ParkForOperator; enter != nil {
		execution.EnterTool = func(waitCtx context.Context, id string, wait bool) (func(context.Context) error, error) {
			if wait && park != nil {
				return park(waitCtx, id)
			}
			if wait {
				return enter(waitCtx, id, true)
			}
			if err := waitCtx.Err(); err != nil {
				return nil, &NotStartedError{Message: "the step was stopped before it ran: " + err.Error(), Cause: err}
			}
			done := make(chan struct{})
			settled = done
			var once sync.Once
			return func(context.Context) error {
				once.Do(func() { close(done) })
				return nil
			}, nil
		}
	}
	// No owner for this step's unit: Run starts and ends one for it.
	result, err := r.Run(WithCallUnit(WithExecutionContext(ctx, execution), ""), call)
	if settled != nil {
		<-settled
	}
	return result, err
}

// StoppedResult is the result of a call the host stopped, with err's text for
// the model: what a handler error becomes, for a composite tool that has to
// say what it had done by then (SetStopResult).
func StoppedResult(callID string, err error) ToolResult { return errorToolResultFromError(callID, err) }
