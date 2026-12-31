//go:build windows || darwin || linux

package cef

/*
#include "shim_input_observe.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const inputDeliveryTimeout = time.Second

// clickReadyTimeout bounds a click's wait for its page. The page answers with a
// frame that begins 500 ms after its first one, and a Mac tab that is not on
// screen gets only about one frame a second (2.3 s was the longest seen).
const clickReadyTimeout = 5 * time.Second

// A click is confirmed by the page. Keys are not: the tool reads the field back
// after two frames, which no key sent before them can miss once it has reached
// the page's compositor thread.
const (
	observeClick = 1
	awaitFrames  = 2
)

const (
	observationArmed     = 1
	observationDelivered = 2
	observationStale     = 4
)

type observedInputSpec struct {
	unit                       string
	kind, first, second, third int32
}

type inputDeliveryError struct {
	code, cause   string
	effectStarted bool
}

func (e *inputDeliveryError) Error() string {
	return fmt.Sprintf("cef input: %s (%s, effect_started=%t)", e.code, e.cause, e.effectStarted)
}
func (e *inputDeliveryError) RefusalCode() string {
	if e.effectStarted {
		return ""
	}
	return e.code
}
func (e *inputDeliveryError) InputDeliveryUnconfirmed() bool { return e.effectStarted }
func (e *inputDeliveryError) InputRefusalCause() string      { return e.cause }

type inputObservation struct {
	status   int
	document ReadContext
	received time.Time
}

// inputDelivery is owned by one pending native unit on one handle. The arm
// and document state are protected by reads.mu, including in the C callbacks.
type inputDelivery struct {
	id       string
	expected ReadContext
	armed    ReadContext
	replaced atomic.Bool
	sentAt   atomic.Pointer[time.Time]
	replies  chan inputObservation
}

var inputDeliverySequence atomic.Uint64

// A waiter may time out while CEF has claimed its command but before it has
// entered the native unit. A zero start time withdraws that unit.
var inputDispatchWithdrawn time.Time

// AwaitFrames returns when the page has drawn two more frames, at once when it
// is hidden and draws none, and with the cause when the page does not answer.
func (h *Host) AwaitFrames(ctx context.Context, handle Handle) error {
	return h.observeInput(ctx, handle, observedInputSpec{unit: "frames", kind: awaitFrames}, h.nativeInputDispatch(handle), nil)
}

// inputDispatch runs a call on the CEF UI thread once its browser may take input.
type inputDispatch func(context.Context, func() error) error

func (h *Host) observeInput(ctx context.Context, handle Handle, spec observedInputSpec, dispatch inputDispatch, send func() error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	started := time.Now()
	expected, pinned := seam.BrowserInputContext(ctx)
	if !pinned {
		expected = ReadContext{}
	}
	p := &inputDelivery{
		id:       fmt.Sprintf("input-%d", inputDeliverySequence.Add(1)),
		expected: expected, replies: make(chan inputObservation, 2),
	}
	h.reads.mu.Lock()
	if h.reads.input[handle] != nil || len(h.reads.input) >= 64 {
		h.reads.mu.Unlock()
		return h.recordInputDelivery(ctx, handle, spec, p.id, expected, started,
			&inputDeliveryError{code: "input_observer_busy", cause: "observer_already_reserved"})
	}
	if h.reads.input == nil {
		h.reads.input = make(map[Handle]*inputDelivery)
	}
	h.reads.input[handle] = p
	h.reads.mu.Unlock()
	defer func() {
		h.reads.mu.Lock()
		delete(h.reads.input, handle)
		h.reads.mu.Unlock()
	}()

	document, err := h.armInputObserver(ctx, handle, spec, p, dispatch)
	if send == nil {
		return err
	}
	if err == nil {
		err = h.sendObservedInput(ctx, handle, spec, p, document, dispatch, send)
	}
	if !document.Valid() {
		document = expected
	}
	return h.recordInputDelivery(ctx, handle, spec, p.id, document, started, err)
}

func (h *Host) armInputObserver(ctx context.Context, handle Handle, spec observedInputSpec, p *inputDelivery, dispatch inputDispatch) (ReadContext, error) {
	limit := inputDeliveryTimeout
	if spec.kind == observeClick {
		limit = clickReadyTimeout
	}
	armCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	request := utf16Units(p.id)
	frame, renderer, document := utf16Units(p.expected.FrameID), utf16Units(p.expected.RendererID), utf16Units(p.expected.ContextID)
	err := dispatch(armCtx, func() error {
		if err := h.refuseRendererGone(handle, spec.unit); err != nil {
			return &inputDeliveryError{code: RendererGoneCode, cause: "renderer_terminated"}
		}
		rc := C.shim_input_observe_arm(C.int(handle), u16ptr(request), C.int(len(request)),
			C.int(p.expected.BrowserID), u16ptr(frame), C.int(len(frame)),
			u16ptr(renderer), C.int(len(renderer)), u16ptr(document), C.int(len(document)),
			C.int(spec.kind), C.int(spec.first), C.int(spec.second), C.int(spec.third))
		switch rc {
		case C.SHIM_INPUT_ARM_SENT:
			return nil
		case C.SHIM_INPUT_ARM_STALE:
			return &inputDeliveryError{code: "input_document_changed", cause: "native_main_frame_changed"}
		default:
			return &inputDeliveryError{code: "input_observer_unavailable", cause: "renderer_arm_not_sent"}
		}
	})
	if err != nil {
		var refused *inputDeliveryError
		if errors.As(err, &refused) {
			return ReadContext{}, refused
		}
		if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
			return ReadContext{}, nativeInputGuardRefusal(err)
		}
		return ReadContext{}, &inputDeliveryError{code: "input_observer_unavailable", cause: "observer_arm_dispatch_interrupted"}
	}
	select {
	case reply := <-p.replies:
		switch reply.status {
		case observationArmed:
			return reply.document, nil
		case observationStale:
			return ReadContext{}, &inputDeliveryError{code: "input_document_changed", cause: "renderer_document_changed"}
		}
		return ReadContext{}, &inputDeliveryError{code: "input_observer_unavailable", cause: "renderer_observer_unavailable"}
	case <-armCtx.Done():
		return ReadContext{}, &inputDeliveryError{code: "input_observer_unavailable", cause: "renderer_arm_not_acknowledged"}
	case <-h.doneCh:
		return ReadContext{}, &inputDeliveryError{code: "input_observer_unavailable", cause: "cef_host_closed"}
	}
}

func (h *Host) sendObservedInput(ctx context.Context, handle Handle, spec observedInputSpec,
	p *inputDelivery, doc ReadContext, dispatch inputDispatch, send func() error) error {
	sendCtx, stopSend := context.WithTimeout(ctx, inputDeliveryTimeout)
	defer stopSend()
	sendDeadline, _ := sendCtx.Deadline()
	frame := utf16Units(doc.FrameID)
	err := dispatch(sendCtx, func() error {
		if err := h.refuseRendererGone(handle, spec.unit); err != nil {
			return &inputDeliveryError{code: RendererGoneCode, cause: "renderer_terminated"}
		}
		if p.replaced.Load() || C.shim_input_observe_matches(C.int(handle), C.int(doc.BrowserID), u16ptr(frame), C.int(len(frame))) == 0 {
			return &inputDeliveryError{code: "input_document_changed", cause: "armed_document_retired_before_dispatch"}
		}
		now := time.Now()
		if !now.Before(sendDeadline) {
			return stoppedInputDispatch(&p.sentAt, context.DeadlineExceeded)
		}
		if sendCtx.Err() != nil || !p.sentAt.CompareAndSwap(nil, &now) {
			return stoppedInputDispatch(&p.sentAt, sendCtx.Err())
		}
		err := send()
		if !time.Now().Before(sendDeadline) {
			return stoppedInputDispatch(&p.sentAt, context.DeadlineExceeded)
		}
		if sendCtx.Err() != nil {
			return stoppedInputDispatch(&p.sentAt, sendCtx.Err())
		}
		return err
	})
	stopSend()
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return stoppedInputDispatch(&p.sentAt, err)
		}
		var refused *inputDeliveryError
		if errors.As(err, &refused) {
			return refused
		}
		var native *DispatchError
		if !errors.As(err, &native) {
			return nativeInputGuardRefusal(err)
		}
		if !native.EffectStarted {
			if native.Code == inputHostUnavailable {
				return native
			}
			return nativeInputGuardRefusal(err)
		}
		return stoppedInputDispatch(&p.sentAt, native)
	}
	sent := *p.sentAt.Load()
	until := sent.Add(inputDeliveryTimeout)
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(until) {
		until = deadline
	}
	wait, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	ownerChanged := false
	confirmed := func(reply inputObservation) bool {
		if reply.status != observationDelivered || reply.received.After(until) {
			return false
		}
		// A human can take the wheel after dispatch. Even a matching trusted
		// event can no longer be attributed to the native unit in that case.
		ownerChanged = checkInputGuard(ctx) != nil
		return !ownerChanged
	}
	select {
	case reply := <-p.replies:
		if confirmed(reply) {
			return nil
		}
	case <-wait.Done():
		// An on-time acknowledgement might have won the UI side of the race.
		select {
		case reply := <-p.replies:
			if confirmed(reply) {
				return nil
			}
		default:
		}
	case <-h.doneCh:
		return &inputDeliveryError{code: "delivery_unconfirmed", cause: "cef_host_closed_after_dispatch", effectStarted: true}
	}
	cause := "trusted_document_ack_timeout"
	if ownerChanged {
		cause = "input_owner_changed_after_dispatch"
	} else if ctx.Err() != nil {
		cause = "caller_stopped_waiting_after_dispatch"
	} else if p.replaced.Load() {
		cause = "armed_document_retired_after_dispatch"
	}
	return &inputDeliveryError{code: "delivery_unconfirmed", cause: cause, effectStarted: true}
}

// The dispatch ticket can be claimed while the callback is still in preflight.
// Only the input unit's own claim establishes that it may have sent events.
func stoppedInputDispatch(sentAt *atomic.Pointer[time.Time], err error) *inputDeliveryError {
	sentAt.CompareAndSwap(nil, &inputDispatchWithdrawn)
	started := !sentAt.Load().IsZero()
	if errors.Is(err, context.DeadlineExceeded) {
		if started {
			return &inputDeliveryError{code: "delivery_unconfirmed", cause: "send_deadline_after_dispatch_started", effectStarted: true}
		}
		return &inputDeliveryError{code: "input_dispatch_timeout", cause: "send_deadline_before_dispatch_started"}
	}
	if started {
		cause := "caller_cancelled_after_dispatch_started"
		var native *DispatchError
		if errors.As(err, &native) && !errors.Is(err, context.Canceled) {
			cause = native.Code
		}
		return &inputDeliveryError{code: "delivery_unconfirmed", cause: cause, effectStarted: true}
	}
	return &inputDeliveryError{code: "input_dispatch_cancelled", cause: "caller_cancelled_before_dispatch"}
}

func nativeInputGuardRefusal(err error) *inputDeliveryError {
	var native *DispatchError
	if errors.As(err, &native) {
		cause := native.Code
		var owner *NativeInputOwnerError
		if errors.As(err, &owner) && owner.Stage != "" {
			cause = owner.Stage
		}
		return &inputDeliveryError{code: native.Code, cause: cause}
	}
	return &inputDeliveryError{code: "native_input_refused", cause: "input_guard_refused"}
}
