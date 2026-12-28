//go:build windows || darwin || linux

package cef

import "C"

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
)

//export goCefInputObservation
func goCefInputObservation(handle C.int, browserID C.int,
	frame *C.ushort, frameLen C.int, request *C.ushort, requestLen C.int,
	renderer *C.ushort, rendererLen C.int, document *C.ushort, documentLen C.int, status C.int) {
	h := getActiveHost()
	if h == nil {
		return
	}
	id := decodeUTF16(request, requestLen)
	doc := ReadContext{BrowserID: int64(browserID), FrameID: decodeUTF16(frame, frameLen),
		RendererID: decodeUTF16(renderer, rendererLen), ContextID: decodeUTF16(document, documentLen)}
	h.reads.mu.Lock()
	defer h.reads.mu.Unlock()
	p := h.reads.input[Handle(handle)]
	if p == nil || p.id != id {
		return
	}
	switch int(status) {
	case observationArmed:
		if p.armed.Valid() || !doc.Valid() || (p.expected.Valid() && p.expected != doc) {
			return
		}
		p.armed = doc
	case observationDelivered:
		sent := p.sentAt.Load()
		if !p.armed.Valid() || p.armed != doc || sent == nil || sent.IsZero() {
			return
		}
	default:
		if p.armed.Valid() {
			return
		}
	}
	select {
	case p.replies <- inputObservation{status: int(status), document: doc, received: time.Now()}:
	default:
	}
}

// Context messages and native sends share CEF's browser UI thread. A document
// replaced while the caller waits to claim dispatch invalidates the arm. A
// delivered reply from the old document can still confirm an already sent unit.
func (h *Host) noteInputDocument(phase int, doc ReadContext) {
	if !doc.Valid() {
		return
	}
	h.reads.mu.Lock()
	defer h.reads.mu.Unlock()
	for _, p := range h.reads.input {
		target := p.expected
		if p.armed.Valid() {
			target = p.armed
		}
		if target.Valid() && target.BrowserID == doc.BrowserID &&
			(phase == 1 && target != doc || phase == 2 && target == doc) {
			p.replaced.Store(true)
			if !p.armed.Valid() { // the old page will not answer any more
				select {
				case p.replies <- inputObservation{status: observationStale}:
				default:
				}
			}
		}
	}
}

func (h *Host) recordInputDelivery(ctx context.Context, handle Handle, spec observedInputSpec, id string,
	doc ReadContext, started time.Time, err error) error {
	dispatch, _ := diag.DispatchFrom(ctx)
	outcome, cause, code, effect := "delivered", "trusted_document_event", "", true
	if err != nil {
		outcome, cause, code, effect = "refused", "native_input_refused", "native_input_refused", false
		var delivery *inputDeliveryError
		var native *DispatchError
		if errors.As(err, &delivery) {
			cause, code, effect = delivery.cause, delivery.code, delivery.effectStarted
		} else if errors.As(err, &native) {
			cause, code, effect = "acquire_host_returned_null", native.Code, native.EffectStarted
		}
		if effect {
			outcome = "delivery_unconfirmed"
		}
	}
	h.log.Info("cef.input.delivery", "module", moduleBrowser, "receipt", true,
		"request_id", id, "dispatch_id", dispatch.ID, "handle", handle, "native_unit", spec.unit,
		"browser_id", doc.BrowserID, "frame_id", doc.FrameID,
		"renderer_id", doc.RendererID, "context_id", doc.ContextID,
		"outcome", outcome, "cause", cause, "error_code", code, "effect_started", effect,
		"elapsed_ms", time.Since(started).Milliseconds())
	return err
}
