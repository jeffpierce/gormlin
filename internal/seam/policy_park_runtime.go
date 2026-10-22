package seam

import "context"

// PolicyParkRuntime is host-private data reacquired from durable authorities
// for one claimed continuation. It is never a Board or bridge projection.
type PolicyParkRuntime struct {
	ConfigRevision     uint64
	GeneralSettings    GeneralSettings
	WorkingTurns       *WorkingTurnSequence
	WorkingRevision    uint64
	StreamID           OpaqueID
	NextStreamSequence int64
}

// PolicyParkRuntimeReader returns exact immutable and append-only runtime
// sources for a previously claimed policy park.
type PolicyParkRuntimeReader interface {
	ReadPolicyParkRuntime(context.Context, OpaqueID, OpaqueID, OpaqueID) (PolicyParkRuntime, error)
}
