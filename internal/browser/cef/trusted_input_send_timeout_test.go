//go:build ceftrustedinput && (windows || linux)

package cef

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
)

func verifyProbeSendTimeouts(t *testing.T, ctx context.Context, host *Host, handle Handle) {
	t.Helper()
	spec := observedInputSpec{unit: "click", kind: observeClick, first: 100, second: 100}
	for _, trial := range []struct {
		name, code, cause string
		started           bool
		callerBudget      time.Duration
	}{
		{"send-queued-timeout", "input_dispatch_timeout", "send_deadline_before_dispatch_started", false, 0},
		{"send-issued-timeout", "delivery_unconfirmed", "send_deadline_after_dispatch_started", true, 500 * time.Millisecond},
	} {
		t.Run(trial.name, func(t *testing.T) {
			p := &inputDelivery{
				id: fmt.Sprintf("input-%d", inputDeliverySequence.Add(1)), replies: make(chan inputObservation, 2),
			}
			host.reads.mu.Lock()
			host.reads.input[handle] = p
			host.reads.mu.Unlock()
			defer func() {
				host.reads.mu.Lock()
				delete(host.reads.input, handle)
				host.reads.mu.Unlock()
			}()
			doc, err := host.armInputObserver(ctx, handle, spec, p)
			if err != nil {
				t.Fatalf("arm timeout probe: %v", err)
			}
			faultCtx, endFault := context.WithTimeout(ctx, 4*time.Second)
			defer endFault()
			stalled := make(chan struct{})
			stall := func() error {
				close(stalled)
				<-faultCtx.Done()
				return nil
			}
			if !trial.started {
				host.Dispatch(faultCtx, DispatchContent, nil, stall)
				select {
				case <-stalled:
				case <-faultCtx.Done():
					t.Fatal("CEF UI never entered the queue blocker")
				}
			}

			call := diag.WithDispatch(ctx, diag.Dispatch{ID: trial.name, Action: "trusted_input_probe"})
			if trial.callerBudget != 0 {
				var cancel context.CancelFunc
				call, cancel = context.WithTimeout(call, trial.callerBudget)
				defer cancel()
			}
			var issued atomic.Int32
			started := time.Now()
			err = host.sendObservedInput(call, handle, spec, p, doc, func() error {
				if err := host.sendClick(call, handle, 100, 100, 0, 1, 0); err != nil {
					return err
				}
				issued.Add(1)
				if trial.started {
					return stall()
				}
				return nil
			})
			elapsed := time.Since(started)
			host.recordInputDelivery(call, handle, spec, p.id, doc, started, err)
			endFault()
			drainCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			if err := host.DoContentContext(drainCtx, func() error { return nil }); err != nil {
				t.Fatalf("drain UI after stalled send: %v", err)
			}
			var delivery *inputDeliveryError
			if !errors.As(err, &delivery) || delivery.code != trial.code || delivery.cause != trial.cause ||
				delivery.InputDeliveryUnconfirmed() != trial.started {
				t.Fatalf("unexpected timeout outcome: %v", err)
			}
			want := int32(0)
			if trial.started {
				want = 1
			}
			if got := issued.Load(); got != want {
				t.Fatalf("after UI resumed: issued=%d, want %d", got, want)
			}
			t.Logf("dispatch_id=%s %v elapsed=%s native_clicks_after_drain=%d", trial.name, delivery, elapsed.Round(time.Millisecond), want)
		})
	}
}
