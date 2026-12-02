package message

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var errPolicyParkSuspended = errors.New("message: durable policy park suspended for shutdown")

// waitForPolicyPark waits only for durable consent on this exact denied
// boundary. It never re-admits input, executes a tool or contacts the provider.
// The caller must reacquire the exact provider before consuming returned consent.
func (a *Authority) waitForPolicyPark(ctx context.Context, job *dispatchJob, parkID seam.OpaqueID) (*seam.PolicyParkResume, error) {
	reader, ok := a.store.(seam.PolicyParkSignalReader)
	if !ok || parkID == "" {
		return nil, errors.New("message: exact policy park signal authority is unavailable")
	}
	a.mu.Lock()
	job.op.policyParkID = parkID
	job.op.parked, job.op.executionActive = true, false
	a.mu.Unlock()
	a.notifyWork(job.op.conversationID) // reads as waiting on the person
	defer func() {
		a.mu.Lock()
		cleared := !job.policySuspended
		if cleared {
			job.op.policyParkID = ""
			job.op.parked = false
		}
		a.mu.Unlock()
		if cleared {
			a.notifyWork(job.op.conversationID)
		}
	}()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	lastCause := ""
	for {
		if ctx.Err() != nil {
			return nil, a.policyParkWaitCancellation(ctx, job)
		}
		signal, err := reader.ReadPolicyParkSignal(ctx, job.op.operationID, parkID)
		if err != nil {
			cause := typedCauseType(err)
			if cause != lastCause {
				a.logWith(job.op.operationID, job.op.traceID).Warn("message: policy park signal unavailable", "effect", "the parked turn keeps waiting and re-reads the signal",
					"park_id", parkID, "cause_type", cause, "terminal_written", false)
				lastCause = cause
			}
		} else {
			lastCause = ""
			switch signal.State {
			case "ready":
				if signal.Resume != nil {
					if err = a.resumeDispatchExecution(ctx, job.op); err != nil {
						return nil, a.policyParkWaitCancellation(ctx, job)
					}
					return signal.Resume, nil
				}
			case "cancel_requested":
				const cause CancellationCause = "policy park cancel ruling stopped the turn"
				request := seam.CancelRequest{Actor: "policy_park", Via: "policy_park.cancel_ruling", Reason: string(cause), Cause: cause}
				a.mu.Lock()
				job.op.cancelRequested = true
				job.op.shutdownCancellation = false
				if job.op.cancellationCause == "" {
					job.op.cancellationCause = cause
				}
				ownsCancel := job.op.cancellationCause == cause
				cancel := job.op.cancelFunc
				cancelCause := job.op.cancelCauseFunc
				a.mu.Unlock()
				a.notifyWork(job.op.conversationID) // reads as cancelling
				if ownsCancel {
					job.op.turn.NoteCancelRequest(request)
					if cancelCause != nil {
						cancelCause(request)
					} else if cancel != nil {
						cancel()
					}
				}
				a.leaveTurnChildrenRunning(job.op, "policy_park")
				return nil, context.Canceled
			case "resumed", "cancelled", "superseded", "settled":
				// Another owner already changed this lifetime. Do not run the
				// boundary again or manufacture a competing terminal outcome.
				job.policySuspended, job.policySuspendCause = true, "owner_changed"
				return nil, errPolicyParkSuspended
			}
		}
		select {
		case <-ctx.Done():
			return nil, a.policyParkWaitCancellation(ctx, job)
		case <-ticker.C:
		}
	}
}

func (a *Authority) policyParkWaitCancellation(ctx context.Context, job *dispatchJob) error {
	a.mu.Lock()
	suspend := a.closing && (!job.op.cancelRequested || job.op.shutdownCancellation)
	if suspend {
		job.policySuspended, job.policySuspendCause = true, "host_shutdown"
	}
	a.mu.Unlock()
	if suspend {
		return errPolicyParkSuspended
	}
	return context.Canceled
}
