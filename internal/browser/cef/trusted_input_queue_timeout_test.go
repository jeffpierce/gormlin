//go:build ceftrustedinput && (windows || linux)

package cef

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
)

func verifyProbeQueueTimeouts(t *testing.T, ctx context.Context, host *Host, shell, handle Handle, url string) {
	t.Helper()
	open, cancelOpen := context.WithTimeout(ctx, 10*time.Second)
	defer cancelOpen()
	headless, err := host.OpenAgentBrowser(open, url+"/headless")
	if err != nil {
		t.Fatal(err)
	}
	defer headless.Close(open)
	for {
		value, _, err := headless.Eval(open, nil, "String(typeof window.probeInputCount)")
		if err == nil && value == "number" {
			break
		}
		select {
		case <-open.Done():
			t.Fatalf("headless probe document unavailable: %v", err)
		case <-time.After(25 * time.Millisecond):
		}
	}
	count := func(handle Handle) string {
		read, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		value, err := host.ReadContextEval(read, handle, nil, "String(window.probeInputCount)")
		if err != nil || value.Value == "undefined" {
			t.Fatalf("read probe count for handle %d: %+v %v", handle, value, err)
		}
		return value.Value
	}
	visibleBefore, headlessBefore := count(handle), count(headless.Handle())
	fault, release := context.WithTimeout(ctx, 5*time.Second)
	defer release()
	stalled := make(chan struct{})
	host.Dispatch(fault, DispatchContent, nil, func() error {
		close(stalled)
		<-fault.Done()
		return nil
	})
	select {
	case <-stalled:
	case <-fault.Done():
		t.Fatal("CEF UI never entered the queue blocker")
	}

	var guards atomic.Int32
	check := func(name string, budget time.Duration, send func(context.Context) error) {
		t.Helper()
		call := diag.WithDispatch(ctx, diag.Dispatch{ID: name, Action: "trusted_input_probe"})
		call = WithInputGuard(call, func() error { guards.Add(1); return nil })
		if budget != 0 {
			var cancel context.CancelFunc
			call, cancel = context.WithTimeout(call, budget)
			defer cancel()
		} else {
			budget = inputDeliveryTimeout
		}
		started := time.Now()
		err := send(call)
		elapsed := time.Since(started)
		var refused *inputDeliveryError
		if !errors.As(err, &refused) || refused.RefusalCode() != "input_dispatch_timeout" ||
			refused.cause != "send_deadline_before_dispatch_started" || elapsed > budget+500*time.Millisecond {
			t.Fatalf("%s after %s: %v", name, elapsed, err)
		}
		t.Logf("dispatch_id=%s %v elapsed=%s", name, refused, elapsed.Round(time.Millisecond))
	}
	check("visible-move", 0, func(call context.Context) error {
		return host.MouseMoveContext(call, handle, 100, 100, 0)
	})
	check("visible-wheel", 100*time.Millisecond, func(call context.Context) error {
		return host.MouseWheelContext(call, handle, 100, 100, 0, -160)
	})
	check("headless-move", 100*time.Millisecond, func(call context.Context) error { return headless.MouseMove(call, 100, 100) })
	check("headless-click", 100*time.Millisecond, func(call context.Context) error { return headless.Click(call, 100, 100) })
	check("headless-wheel", 100*time.Millisecond, func(call context.Context) error { return headless.Wheel(call, 100, 100, 0, -160) })
	check("headless-key", 100*time.Millisecond, func(call context.Context) error {
		return headless.Keys(call, []KeyInput{{EventType: KeyRawKeyDown, WindowsKeyCode: 'A'}})
	})

	key, ok := host.BrowserKey(handle)
	if !ok {
		t.Fatal("missing visible browser key")
	}
	var presentationGuard atomic.Bool
	for _, trial := range []struct {
		name string
		wait func(context.Context) error
	}{
		{"viewport-bounds", func(call context.Context) error { _, err := host.ContentBoundsContext(call, shell); return err }},
		{"viewport-preflight", func(call context.Context) error { _, err := host.SurfacePreflightContext(call, handle); return err }},
		{"viewport-visibility", func(call context.Context) error { _, err := host.WindowReadbackContext(call, handle); return err }},
		{"viewport-apply", func(call context.Context) error {
			_, err := host.ApplyBrowserPresentation(call, key, Rect{W: 800, H: 600}, Rect{W: 800, H: 600}, nil, 1, true,
				func() error { presentationGuard.Store(true); return nil }).Wait(call)
			return err
		}},
	} {
		call, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		err := trial.wait(call)
		cancel()
		var dispatch *DispatchError
		if !errors.As(err, &dispatch) || dispatch.EffectStarted || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("%s: expected queued dispatch timeout: %v", trial.name, err)
		}
		t.Logf("%s: %v cause=%v", trial.name, dispatch, dispatch.Cause)
	}
	release()
	drainProbeUI(t, ctx, host)
	time.Sleep(250 * time.Millisecond)
	visibleAfter, headlessAfter := count(handle), count(headless.Handle())
	if guards.Load() != 0 || presentationGuard.Load() || visibleAfter != visibleBefore || headlessAfter != headlessBefore {
		t.Fatalf("after drain: input_guards=%d presentation_guard=%t visible=%s->%s headless=%s->%s",
			guards.Load(), presentationGuard.Load(), visibleBefore, visibleAfter, headlessBefore, headlessAfter)
	}
	t.Logf("after drain: input_guards=0 presentation_guard=false visible_events=%s->%s headless_events=%s->%s",
		visibleBefore, visibleAfter, headlessBefore, headlessAfter)

	verifyProbeMoveClaim(t, ctx, host, handle)
	if err := host.Show(handle, false); err != nil {
		t.Fatal(err)
	}
	sibling := showInputProbe(t, host, url+"/sibling")
	time.Sleep(250 * time.Millisecond)
	if err := verifyTrustedProbeInput(t, ctx, host, sibling, "queue-timeout-sibling"); err != nil {
		t.Fatal(err)
	}
	t.Logf("trusted click/key delivered to sibling handle=%d after queue drain", sibling)
}

func drainProbeUI(t *testing.T, ctx context.Context, host *Host) {
	t.Helper()
	drain, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := host.DoContentContext(drain, func() error { return nil }); err != nil {
		t.Fatalf("drain stalled UI: %v", err)
	}
}

func verifyProbeMoveClaim(t *testing.T, ctx context.Context, host *Host, handle Handle) {
	t.Helper()
	fault, release := context.WithTimeout(ctx, 2*time.Second)
	defer release()
	call, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	call = diag.WithDispatch(call, diag.Dispatch{ID: "visible-move-claimed", Action: "trusted_input_probe"})
	var sends atomic.Int32
	err := host.sendUnobservedInput(call, handle, "mouse_move", host.nativeInputDispatch(handle), func() error {
		sends.Add(1)
		<-fault.Done()
		return nil
	})
	var delivery *inputDeliveryError
	if !errors.As(err, &delivery) || !delivery.InputDeliveryUnconfirmed() ||
		delivery.cause != "send_deadline_after_dispatch_started" {
		t.Fatalf("claimed send must return unconfirmed: %v", err)
	}
	release()
	drainProbeUI(t, ctx, host)
	if sends.Load() != 1 {
		t.Fatalf("claimed sends after drain=%d", sends.Load())
	}
	t.Logf("dispatch_id=visible-move-claimed %v send_bodies_after_drain=1", delivery)
}
