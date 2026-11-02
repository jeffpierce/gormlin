package message

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) nativeHostTools(ctx context.Context, job *dispatchJob, attemptID seam.OpaqueID) *seam.HostToolControl {
	host := hostToolsControl(ctx, a.toolRegistry, a.logWith(job.op.operationID, job.op.traceID),
		a.hostToolAdmission(job.op), a.operatorWaitClass(), job.hostDefinitions, attemptID)
	a.attachSecretInput(ctx, job.op, host)
	a.attachNativeApproval(ctx, job.op, host)
	return host
}

func (a *Authority) attachSecretInput(dispatchCtx context.Context, op *opState, host *seam.HostToolControl) {
	if host == nil || a.secretInput == nil {
		return
	}
	host.SecretInput = func(adapterCtx context.Context, callID string, question seam.SecretInputQuestion) (answer seam.SecretInputAnswer, err error) {
		if callID == "" {
			return seam.SecretInputAnswer{}, errors.New("secure input requires a native question identity")
		}
		ctx, cancel := hostToolContext(dispatchCtx, adapterCtx)
		defer cancel()
		finish, err := a.enterOperatorWait(ctx, op, callID)
		if err != nil {
			return seam.SecretInputAnswer{}, err
		}
		defer func() {
			if recover() != nil {
				err = errors.New("secure operator input failed")
			}
			err = errors.Join(err, finish(ctx))
			if err != nil {
				answer = seam.SecretInputAnswer{}
			}
		}()
		return a.secretInput(ctx, callID, question)
	}
}
