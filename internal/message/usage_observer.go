package message

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type dispatchUsageObserver struct {
	store           seam.UsageWriter
	retention       *nativeUsageRetention
	id              seam.OpaqueID
	nativeTurnReady chan struct{}
	nativeTurnOnce  sync.Once
	nativeTurnMu    sync.RWMutex
	nativeTurnErr   error
	preIssue        func(context.Context) error
	preIssueErr     error
	onEffect        func(time.Time)
	onHandoff       func(context.Context)
	guideTokens     *int64
	// Any ambiguous marker error remains possible effect. Only the usage
	// owner's explicit refusal before its effect write proves no effect.
	effectAttempted bool
	failure         error
}

func (a *Authority) newDispatchUsageObserver(job *dispatchJob, req seam.DispatchRequest, id seam.OpaqueID, preparingContext bool) *dispatchUsageObserver {
	observer := &dispatchUsageObserver{store: a.usageStore, retention: a.usageRetention, id: id, nativeTurnReady: make(chan struct{}), onEffect: func(at time.Time) {
		rememberPolicyEffect(job, req.Credential)
		if !job.currentAttemptEffect {
			job.currentAttemptEffect = true
			job.currentAttemptEffectAt = at
		}
	}}
	if !preparingContext {
		observer.onHandoff = func(ctx context.Context) { a.settleInboxDispatch(ctx, job, true, "") }
	}
	if req.Binding.ExecutionMode == seam.ExecutionModeOrdinary {
		observer.preIssue = func(ctx context.Context) error {
			return a.checkChildProviderInput(ctx, job, preparingContext, "before_effect")
		}
	}
	return observer
}

func (o *dispatchUsageObserver) RecordEncodedGuide(tokens int64) {
	o.guideTokens = &tokens
}

func (o *dispatchUsageObserver) BeforeEffect(ctx context.Context, e seam.UsageEffect) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if o.preIssue != nil && !o.effectAttempted {
		if o.preIssueErr == nil {
			o.preIssueErr = o.preIssue(ctx)
		}
		if o.preIssueErr != nil {
			return o.preIssueErr
		}
	}
	at := time.Now().UTC()
	e.GuideTokens = o.guideTokens
	err := o.store.MarkEffect(ctx, o.id, e)
	var refused seam.UsageEffectRefusal
	if errors.As(err, &refused) && refused.NoEffectQualified() {
		return err
	}
	o.effectAttempted = true
	if o.onEffect != nil {
		o.onEffect(at)
	}
	return err
}

func (o *dispatchUsageObserver) DispatchStarted(ctx context.Context, at time.Time) error {
	writer, ok := o.store.(seam.UsageDispatchWriter)
	if !ok {
		return errors.New("usage dispatch marker unavailable")
	}
	capture, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return writer.MarkDispatched(capture, o.id, at)
}

// ObserveProviderHandoff is called synchronously by the adapter once the
// provider accepted the request, before it handles output or invokes native
// host tools.
func (o *dispatchUsageObserver) ObserveProviderHandoff(ctx context.Context) {
	if notify := o.onHandoff; notify != nil {
		o.onHandoff = nil
		notify(ctx)
	}
}
func (o *dispatchUsageObserver) Observe(ctx context.Context, e seam.UsageObservation) error {
	capture, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	err := o.store.Observe(capture, o.id, e)
	if err != nil {
		o.failure = err
	}
	return err
}

func (o *dispatchUsageObserver) ObserveLate(ctx context.Context, e seam.UsageObservation) error {
	if ctx == nil {
		return errors.New("late usage context unavailable")
	}
	select {
	case <-o.nativeTurnReady:
		o.nativeTurnMu.RLock()
		err := o.nativeTurnErr
		o.nativeTurnMu.RUnlock()
		if err != nil {
			return err
		}
	case <-ctx.Done():
		return ctx.Err()
	}
	writer, ok := o.store.(seam.LateUsageWriter)
	if !ok {
		return errors.New("late usage observer unavailable")
	}
	capture, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return writer.ObserveLate(capture, o.id, e)
}

func (o *dispatchUsageObserver) ObserveNativeTurn(ctx context.Context, session seam.ProviderSession) error {
	writer, ok := o.store.(seam.NativeUsageTurnWriter)
	if !ok {
		err := errors.New("native usage turn authority unavailable")
		o.publishNativeTurn(err)
		return err
	}
	if ctx == nil {
		err := errors.New("native usage turn context unavailable")
		o.publishNativeTurn(err)
		return err
	}
	err := writer.BindNativeTurn(ctx, o.id, session)
	o.publishNativeTurn(err)
	return err
}

func (o *dispatchUsageObserver) publishNativeTurn(err error) {
	o.nativeTurnOnce.Do(func() {
		o.nativeTurnMu.Lock()
		o.nativeTurnErr = err
		o.nativeTurnMu.Unlock()
		close(o.nativeTurnReady)
	})
}
