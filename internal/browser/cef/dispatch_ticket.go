//go:build windows || darwin || linux

package cef

import "context"

type DispatchAdmission uint8

const (
	DispatchOrdinary DispatchAdmission = iota
	DispatchContent
	DispatchLifecycle
	dispatchBrowserStop
)

type DispatchObservation struct {
	ID               uint64
	Settled          bool
	ExecutionClaimed bool
	EffectStarted    bool
	Error            error
}

// DispatchTicket remains valid after a caller stops waiting. Wait itself never
// cancels the operation. Its construction context owns queued cancellation.
type DispatchTicket struct {
	result  retainedObservation[DispatchObservation]
	host    *Host
	request *doRequest
}

func (t *DispatchTicket) Observe() (DispatchObservation, <-chan struct{}) { return t.result.observe() }
func (t *DispatchTicket) Wait(ctx context.Context) (DispatchObservation, error) {
	o, err := waitObservation(ctx, &t.result, func(o DispatchObservation) bool { return o.Settled })
	if err != nil {
		return o, &DispatchError{Code: "effect_interrupted", EffectStarted: o.EffectStarted || o.ExecutionClaimed, Cause: err}
	}
	return o, o.Error
}

func (t *DispatchTicket) settle(err error, started bool) {
	t.result.update(func(o *DispatchObservation) {
		if o.Settled {
			return
		}
		o.Settled, o.EffectStarted, o.Error = true, started, err
	})
}

func (h *Host) Dispatch(ctx context.Context, admission DispatchAdmission, guard func() error, fn func() error) *DispatchTicket {
	return h.enqueueDispatch(ctx, admission, guard, fn)
}
