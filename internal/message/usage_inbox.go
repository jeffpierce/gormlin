package message

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// inboxDispatchWriteError separates the local inbox write from the adapter's
// result. Its message is safe for diagnostics; callers can inspect the original
// error without copying its storage details into the attempt record.
type inboxDispatchWriteError struct {
	err          error
	dispatchErr  error // independent of this write, if dispatch itself also failed
	markDelivery bool  // attempted FinishInbox(true), not fallback failure settlement
	beforeSend   bool  // adapter aborted at the dispatch callback, before sending
}

func (e *inboxDispatchWriteError) Error() string {
	return "provider inbox delivery state could not be saved"
}
func (e *inboxDispatchWriteError) Unwrap() error { return e.err }

func (e *inboxDispatchWriteError) DispatchCause() seam.UnderlyingCause {
	return seam.UnderlyingCause{Source: "message.provider_attempt", Type: "inbox_write_failed", Message: e.Error()}
}

// ProviderDispatchBlockedCause is the callback failure the adapter and retry
// owner share. Post-send and deferred settlements are not adapter failures.
func (e *inboxDispatchWriteError) ProviderDispatchBlockedCause() (seam.Cause, bool) {
	if !e.beforeSend {
		return seam.Cause{}, false
	}
	cause := e.DispatchCause()
	return seam.Cause{Source: cause.Source, Type: cause.Type, Phase: seam.PhaseCommit, Detail: cause.Message}, true
}

// joinInboxDispatchWriteError keeps the write failure distinct while preserving
// an independent earlier dispatch error, if any.
func joinInboxDispatchWriteError(dispatchErr, writeErr error) error {
	if writeErr == nil {
		return dispatchErr
	}
	local := &inboxDispatchWriteError{err: writeErr, dispatchErr: dispatchErr}
	if dispatchErr == nil {
		return local
	}
	return errors.Join(local, dispatchErr)
}

// Isolated callers can dispatch without an accounting owner. They still must
// not call an inbox item definitely unsent merely because no usage marker exists.
func (a *Authority) dispatchWithoutUsage(ctx context.Context, job *dispatchJob, adapter seam.ProviderAdapter,
	req seam.DispatchRequest, sink seam.StreamSink, preparingContext bool) (seam.DispatchOutcome, error) {
	if preparingContext {
		return a.dispatchObservedModel(ctx, job, adapter, req, sink)
	}
	previousPossible := job.possibleProviderEffect
	job.currentAttemptEffect, job.possibleProviderEffect = true, true
	job.currentAttemptEffectAt = time.Now().UTC()
	result, err := a.dispatchObservedModel(ctx, job, adapter, req, sink)
	if result.Started != nil && !*result.Started {
		job.currentAttemptEffect, job.possibleProviderEffect = false, previousPossible
		job.currentAttemptEffectAt = time.Time{}
	} else if err == nil && result.Failure == nil {
		if writeErr := a.finishInboxDispatch(ctx, job, true, ""); writeErr != nil {
			err = &inboxDispatchWriteError{err: writeErr, markDelivery: true}
		}
	}
	return result, err
}
