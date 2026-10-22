package seam

import "context"

// PolicyParkContinuation is private to the message host. It is never a page
// response. Accepted/Command are original immutable sources; ClaimEndpoint is
// the qualified current executor, not a replacement for original provenance.
type PolicyParkContinuation struct {
	ParkID        OpaqueID             `json:"park_id"`
	ClaimID       OpaqueID             `json:"claim_id"`
	ClaimEndpoint SurfaceEndpoint      `json:"claim_endpoint"`
	Checkpoint    PolicyParkCheckpoint `json:"checkpoint"`
	Command       SendCommand          `json:"command"`
	Accepted      Accepted             `json:"accepted"`
}

type PolicyParkContinuationHost interface {
	ClaimPolicyPark(context.Context, OpaqueID, OpaqueID) (PolicyParkContinuation, error)
}
