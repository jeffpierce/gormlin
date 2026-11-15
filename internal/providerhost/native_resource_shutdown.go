package providerhost

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/provider/codex/managedbroker"
)

type nativeResourceCloseObservation struct {
	Started, Settled, Retired bool
	Err                       error
}

// close seals preparation once and joins the same retained shutdown owner.
// The caller's context bounds its wait, never native cleanup or accounting.
func (o *nativeResourceOwner) close(ctx context.Context) error {
	if o == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	o.mu.Lock()
	if o.closeDone == nil {
		o.closed = true
		o.closeDone = make(chan struct{})
		brokers := o.closeBrokersLocked()
		o.signalCloseLocked()
		go o.closeBrokers(brokers)
	}
	done := o.closeDone
	o.mu.Unlock()
	select {
	case <-done:
	default:
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	o.mu.RLock()
	defer o.mu.RUnlock()
	return o.closeErr
}

// Settled records a returned close procedure, not proof that a failed native
// cleanup retired. Only Retired permits dependent owners to be released.
// A retained process/home error is not retried or converted into clean closure.
func (o *nativeResourceOwner) observeClose() (nativeResourceCloseObservation, <-chan struct{}) {
	if o == nil {
		return nativeResourceCloseObservation{Settled: true, Retired: true}, nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closeChanged == nil {
		o.closeChanged = make(chan struct{})
	}
	state := nativeResourceCloseObservation{Started: o.closeDone != nil, Err: o.closeErr}
	if o.closeDone != nil {
		select {
		case <-o.closeDone:
			state.Settled, state.Retired = true, o.closeErr == nil
		default:
		}
	}
	return state, o.closeChanged
}

func (o *nativeResourceOwner) signalCloseLocked() {
	if o.closeChanged != nil {
		close(o.closeChanged)
	}
	o.closeChanged = make(chan struct{})
}

func (o *nativeResourceOwner) closeBrokersLocked() []*managedbroker.Coordinator {
	seen := make(map[*managedbroker.Coordinator]bool)
	var brokers []*managedbroker.Coordinator
	add := func(bundle *nativeResourceBundle) {
		if bundle != nil && bundle.broker != nil && !seen[bundle.broker] {
			seen[bundle.broker] = true
			brokers = append(brokers, bundle.broker)
		}
	}
	for _, bundle := range o.bundles {
		add(bundle)
	}
	add(o.bundle)
	return brokers
}

func (o *nativeResourceOwner) closeBrokers(brokers []*managedbroker.Coordinator) {
	results := make(chan error, len(brokers))
	// Start every retained installation before waiting: one slow broker must not
	// leave another installation admitting work because map order chose it last.
	for _, broker := range brokers {
		go func(b *managedbroker.Coordinator) { results <- b.Close(context.Background()) }(broker)
	}
	var result error
	for range brokers {
		err := <-results
		result = errors.Join(result, err)
		if err != nil {
			o.mu.Lock()
			o.closeErr = result
			o.signalCloseLocked()
			o.mu.Unlock()
		}
	}
	o.recordClose(result, len(brokers))
	o.mu.Lock()
	// Preserve immutable bundle/route identities even when close is uncertain.
	// They stay fenced by closed; no caller can reopen this owner on a retry.
	o.closeErr = result
	close(o.closeDone)
	o.signalCloseLocked()
	o.mu.Unlock()
}

func (o *nativeResourceOwner) recordClose(result error, count int) {
	if o.log == nil {
		return
	}
	attrs := []any{"module", "providerhost", "receipt", true, "resource_count", count,
		"close_settled", true, "native_retired", result == nil}
	if result != nil {
		o.log.Warn("native resource close unconfirmed", append(attrs, "effect", "native cleanup is unconfirmed; resource identities and dependent owners remain retained", "cause_type", "close_unconfirmed")...)
	} else {
		o.log.Info("native resources closed", append(attrs, "cause_type", "closed")...)
	}
}
