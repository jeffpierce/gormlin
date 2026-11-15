//go:build windows || darwin || linux

package cef

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// This receipt is a projection of the native ticket, not a second dispatcher.
// The ticket retains the callback and its UTF-16 buffers until actual return.
type webmcpPostReceipt struct {
	ticket *DispatchTicket
	handle int32
	callID string
}

func (r *webmcpPostReceipt) Observe() (seam.WebMCPPostObservation, <-chan struct{}) {
	o, changed := r.ticket.Observe()
	return webmcpPostObservation(o, o.Error), changed
}

func (r *webmcpPostReceipt) Wait(ctx context.Context) (seam.WebMCPPostObservation, error) {
	o, err := r.ticket.Wait(ctx)
	if o.Settled {
		err = o.Error
	} // exact settlement wins a racing wait cancellation
	observed := webmcpPostObservation(o, err)
	if err == nil && o.Settled {
		return observed, nil
	}
	return observed, &seam.WebMCPPostError{Code: observed.Code, Handle: r.handle,
		CallID: r.callID, Delivery: observed.Delivery, Receipt: r}
}

func webmcpPostObservation(o DispatchObservation, err error) seam.WebMCPPostObservation {
	result := seam.WebMCPPostObservation{DispatchID: o.ID, Settled: o.Settled, Delivery: seam.WebMCPDeliveryNotStarted}
	if o.EffectStarted || (!o.Settled && o.ExecutionClaimed) {
		result.Delivery = seam.WebMCPDeliveryUncertain
	}
	if o.Settled && err == nil {
		result.Delivery = seam.WebMCPDeliveryDispatched
		return result
	}
	var dispatch *DispatchError
	var post *seam.WebMCPPostError
	// Inspect dispatch evidence before context errors (DispatchError unwraps).
	switch {
	case errors.As(err, &dispatch):
		if dispatch.EffectStarted {
			result.Delivery = seam.WebMCPDeliveryUncertain
		}
		switch {
		case dispatch.Code == RendererGoneCode:
			result.Code = seam.WebMCPPostRendererGone
		case errors.Is(err, ErrHostClosed):
			result.Code = seam.WebMCPPostClosed
		case errors.Is(err, ErrHostBusy):
			result.Code = seam.WebMCPPostBusy
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			result.Code = seam.WebMCPPostTimeout
		default:
			result.Code = seam.WebMCPPostUnavailable
		}
	case errors.As(err, &post):
		// The C callback's nonzero return proves it did not call send.
		result.Code, result.Delivery = post.Code, post.Delivery
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		result.Code = seam.WebMCPPostTimeout
	case err != nil:
		result.Code = seam.WebMCPPostUnavailable
	}
	if !o.Settled && result.Code == "" {
		result.Code = seam.WebMCPPostTimeout
	}
	return result
}
