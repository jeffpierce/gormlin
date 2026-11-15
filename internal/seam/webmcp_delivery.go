package seam

import "context"

// WebMCPDelivery describes the Execute message, not whether a page rolled back
// an effect. Dispatched means native send_process_message returned; it is not a
// page execution acknowledgement. Uncertain must never authorize a replay.
type WebMCPDelivery string

const (
	WebMCPDeliveryNotStarted WebMCPDelivery = "not_started"
	WebMCPDeliveryDispatched WebMCPDelivery = "dispatched"
	WebMCPDeliveryUncertain  WebMCPDelivery = "uncertain"
)

// WebMCPPostObservation is retained for exactly one native dispatch. A settled
// error with Delivery=not_started proves that message was not sent. An
// unsettled execution claim is uncertain even before the effect entry is seen.
type WebMCPPostObservation struct {
	DispatchID uint64
	Settled    bool
	Delivery   WebMCPDelivery
	Code       string
}

// WebMCPPostReceipt never posts or retries. Wait cancellation stops only that
// wait; Observe/Wait remain available to the original call's cleanup owner.
// The changed channel closes on the next observation change.
type WebMCPPostReceipt interface {
	Observe() (WebMCPPostObservation, <-chan struct{})
	Wait(context.Context) (WebMCPPostObservation, error)
}
