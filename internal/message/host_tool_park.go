package message

import (
	"context"
	"sync"
)

// parkRunningTool lets a host tool that is already running wait on the person
// the way an operator-wait tool does. Entering the operator wait from inside
// the call would wait for the call's own admitted host call to drain, so the
// call releases it first; it then takes its turn at the operation's operator
// wait (queued behind any other), and on resume its host call is counted
// again before the wait ends, so a wait promoted next still waits for it and
// the registry's own completion balances the count.
func (a *Authority) parkRunningTool(op *opState) func(context.Context, string) (func(context.Context) error, error) {
	return func(ctx context.Context, callID string) (func(context.Context) error, error) {
		a.leaveTool(op)
		complete, err := a.enterOperatorWait(ctx, op, callID)
		if err != nil {
			a.readmitTool(op)
			return nil, err
		}
		var once sync.Once
		return func(doneCtx context.Context) error {
			var resumeErr error
			once.Do(func() {
				a.readmitTool(op)
				resumeErr = complete(doneCtx)
			})
			return resumeErr
		}, nil
	}
}

// readmitTool counts again a host call that parked. It does not wait at the
// operator gate: the call was admitted before it parked and is still running.
func (a *Authority) readmitTool(op *opState) {
	a.mu.Lock()
	op.hostCalls++
	a.mu.Unlock()
}
