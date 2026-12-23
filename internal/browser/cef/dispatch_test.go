//go:build windows

package cef

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"
)

func dispatchTestHost() *Host {
	return &Host{log: slog.New(slog.NewTextHandler(io.Discard, nil)), cmdCh: make(chan *doRequest, 1), browserStopCh: make(chan *doRequest, 1), stopCh: make(chan struct{}), doneCh: make(chan struct{})}
}

func dispatchReply(t *testing.T, ch <-chan error) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(2 * time.Second):
		t.Fatal("dispatch reply did not arrive")
		return nil
	}
}

func assertDispatchError(t *testing.T, err error, code string, started bool, cause error) {
	t.Helper()
	var typed *DispatchError
	if !errors.As(err, &typed) || typed.Code != code || typed.EffectStarted != started || (cause != nil && !errors.Is(err, cause)) {
		t.Fatalf("dispatch error = %#v, want %s started=%t cause=%v", err, code, started, cause)
	}
}

// Queue contract support: the production executeRequest must never invoke a
// queued request after cancellation won, even when the pump later drains it.
func TestDispatchQueuedCancellationNeverExecutes(t *testing.T) {
	h := dispatchTestHost()
	defer h.closeDispatch()
	ctx, cancel := context.WithCancel(context.Background())
	var ran atomic.Bool
	reply := make(chan error, 1)
	go func() { reply <- h.DoContext(ctx, func() error { ran.Store(true); return nil }) }()
	r := <-h.cmdCh
	cancel()
	assertDispatchError(t, dispatchReply(t, reply), "cancelled_before_start", false, context.Canceled)
	h.executeRequest(r)
	if ran.Load() {
		t.Fatal("cancelled queued function executed")
	}
	// Also check execution-boundary cancellation before caller cleanup runs.
	boundary := &doRequest{ctx: ctx, fn: func() error { ran.Store(true); return nil }, reply: make(chan error, 1), queuedAt: time.Now()}
	h.executeRequest(boundary)
	assertDispatchError(t, dispatchReply(t, boundary.reply), "cancelled_before_start", false, context.Canceled)
	if ran.Load() {
		t.Fatal("execution boundary ignored cancellation")
	}
}

// The context's own cancellation runs beside the waiting caller: it can have
// won the request without having settled the ticket yet.
func TestDispatchCancellationStillSettlingDidNotStart(t *testing.T) {
	h := dispatchTestHost()
	defer h.closeDispatch()
	r := &doRequest{ticket: &DispatchTicket{host: h}}
	r.state.Store(dispatchCancelled)
	assertDispatchError(t, h.interruptRequest(r, context.Canceled), "cancelled_before_start", false, context.Canceled)
}

func TestDispatchStartedCancellationIsInterruptedAndActualReplyWins(t *testing.T) {
	h := dispatchTestHost()
	defer h.closeDispatch()
	ctx, cancel := context.WithCancel(context.Background())
	entered, release, settled := make(chan struct{}), make(chan struct{}), make(chan struct{})
	reply := make(chan error, 1)
	actual := errors.New("actual native outcome")
	go func() { reply <- h.DoContext(ctx, func() error { close(entered); <-release; return actual }) }()
	r := <-h.cmdCh
	go func() { h.executeRequest(r); close(settled) }()
	<-entered
	cancel()
	assertDispatchError(t, dispatchReply(t, reply), "effect_interrupted", true, context.Canceled)
	close(release)
	<-settled
	// Cancellation never overwrites the actual eventual callback receipt.
	if err := h.interruptRequest(r, context.Canceled); !errors.Is(err, actual) {
		t.Fatalf("actual result lost: %v", err)
	}
}

func TestDispatchFullClosedAndDeadlineRefuseWithoutEffect(t *testing.T) {
	h := dispatchTestHost()
	queued := &doRequest{ctx: context.Background(), fn: func() error { t.Error("closed-host queued callback executed"); return nil }, reply: make(chan error, 1), queuedAt: time.Now()}
	h.cmdCh <- queued
	assertDispatchError(t, h.Do(func() error { t.Error("full queue callback executed"); return nil }), "queue_full", false, ErrHostBusy)
	h.closeDispatch()
	assertDispatchError(t, dispatchReply(t, queued.reply), "host_unavailable", false, ErrHostClosed)
	h.executeRequest(queued)
	assertDispatchError(t, h.Do(func() error { t.Error("closed callback executed"); return nil }), "host_unavailable", false, ErrHostClosed)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	assertDispatchError(t, h.DoContext(ctx, func() error { t.Error("expired callback executed"); return nil }), "dispatch_timeout", false, context.DeadlineExceeded)
}

func TestDispatchBrowserStopRunsAheadOfFullOrdinaryQueue(t *testing.T) {
	h := dispatchTestHost()
	defer h.closeDispatch()
	ctx := context.Background()
	var calls []string
	ordinary := h.Dispatch(ctx, DispatchOrdinary, nil, func() error {
		calls = append(calls, "ordinary")
		return nil
	})
	stop := h.Dispatch(ctx, dispatchBrowserStop, nil, func() error {
		calls = append(calls, "stop")
		return nil
	})
	if len(h.cmdCh) != 1 || len(h.browserStopCh) != 1 {
		t.Fatal("browser Stop and ordinary work did not get separate admission")
	}
	h.executeBeforeOrdinary(<-h.cmdCh)
	for _, ticket := range []*DispatchTicket{stop, ordinary} {
		if observation, _ := ticket.Observe(); !observation.Settled || observation.Error != nil {
			t.Fatalf("dispatch not served: %+v", observation)
		}
	}
	if len(calls) != 2 || calls[0] != "stop" || calls[1] != "ordinary" {
		t.Fatalf("dispatch order = %v", calls)
	}
	stopping := h.Dispatch(ctx, dispatchBrowserStop, nil, func() error {
		t.Error("queued browser Stop executed after native retirement")
		return nil
	})
	h.closeDispatch()
	if observation, _ := stopping.Observe(); !observation.Settled || !errors.Is(observation.Error, ErrHostClosed) {
		t.Fatalf("retirement left browser Stop pending: %+v", observation)
	}
}

func TestDispatchPanicSettlesAndNextRequestRuns(t *testing.T) {
	h := dispatchTestHost()
	defer h.closeDispatch()
	panicRequest := &doRequest{ctx: context.Background(), fn: func() error { panic("synthetic panic body must not enter logs") }, reply: make(chan error, 1), queuedAt: time.Now()}
	h.executeRequest(panicRequest)
	assertDispatchError(t, dispatchReply(t, panicRequest.reply), "effect_interrupted", true, nil)
	ran := false
	next := &doRequest{ctx: context.Background(), fn: func() error { ran = true; return nil }, reply: make(chan error, 1), queuedAt: time.Now()}
	h.executeRequest(next)
	if err := dispatchReply(t, next.reply); err != nil || !ran {
		t.Fatalf("successor callback lost after panic: %v", err)
	}
}
