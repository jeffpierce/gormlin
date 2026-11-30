package seam

import (
	"context"
	"time"
)

const (
	CodeOrphanHeld       Code = "ERR-ORPHAN-HELD"
	SchemaOrphanReleased      = "gormlin.conversation.orphan-released.v1"
)

// Schema names of the owner-recovery routes. The bridge registers them; the
// generated TypeScript wire layer exports the same strings.
const (
	SchemaOrphanInspect       = "gormlin.conversation.orphan-inspect.v1"
	SchemaOrphanRelease       = "gormlin.conversation.orphan-release.v1"
	SchemaNativeOrphanAbandon = "gormlin.conversation.native-orphan-abandon.v1"
)

// HostProcessState is what an observer found of a recorded owner process.
type HostProcessState string

const (
	HostProcessAlive       HostProcessState = "alive"
	HostProcessDead        HostProcessState = "dead"
	HostProcessUnavailable HostProcessState = "unavailable"
	HostProcessFailed      HostProcessState = "failed"
	HostProcessUnsupported HostProcessState = "unsupported"
	HostProcessInterrupted HostProcessState = "interrupted"
)

// OrphanReleaseAction is the one release the host qualifies for an orphaned
// dispatch; empty means none.
type OrphanReleaseAction string

const (
	OrphanReleaseNone     OrphanReleaseAction = ""
	OrphanReleaseOrdinary OrphanReleaseAction = "release_ordinary"
	OrphanAbandonNative   OrphanReleaseAction = "abandon_native"
)

// OrphanReleaseOutcome is how a release or a native abandonment ended.
type OrphanReleaseOutcome string

const (
	OrphanReleasedUnobserved  OrphanReleaseOutcome = "released_unobserved"
	OrphanAbandonedUnobserved OrphanReleaseOutcome = "abandoned_unobserved"
)

// HostProcessIdentity is captured by the host, never accepted from a page.
// CreationToken is an opaque, exact OS process incarnation value, not a
// formatted clock. Linux includes the boot identity and /proc starttime ticks.
type HostProcessIdentity struct {
	MachineID     string `json:"machine_id"`
	PID           uint32 `json:"pid"`
	CreationToken string `json:"creation_token"`
}

type HostProcessObservation struct {
	State      string    `json:"state"` // alive, dead, unavailable, failed, unsupported, interrupted
	Reason     string    `json:"reason"`
	ObservedAt time.Time `json:"observed_at"`
}

// OrphanOwner is the page-facing form of a HostProcessObservation.
type OrphanOwner struct {
	State      HostProcessState `json:"state"`
	Reason     string           `json:"reason"`
	ObservedAt time.Time        `json:"observed_at"`
}

// Wire is the observation as the page receives it.
func (o HostProcessObservation) Wire() OrphanOwner {
	return OrphanOwner{State: HostProcessState(o.State), Reason: o.Reason, ObservedAt: o.ObservedAt}
}

type HostProcessObserver func(context.Context, HostProcessIdentity) HostProcessObservation

// OrphanOutcome is what the host resolved about an orphan's process group
// after the host that created it was gone. Killed says a termination request
// was issued for the group; Ended says the group cannot hold live members any
// more, so the job's record settles instead of being held. Cause names how the
// host decided that, in the platform's own words.
type OrphanOutcome struct {
	Killed bool   `json:"killed"`
	Ended  bool   `json:"ended"`
	Cause  string `json:"cause"`
}

type OrphanInspectRequest struct {
	// Recovery is host-only AI provenance. GUI requests leave it nil.
	Recovery *WorkerRecoveryInvocation `json:"-"`
	AttachmentCoordinate
	OperationID        OpaqueID `json:"operation_id"`
	ExpectedHeadID     OpaqueID `json:"-"`
	ExpectedGeneration int      `json:"-"`
}

type OrphanInspection struct {
	OperationID    OpaqueID            `json:"operation_id"`
	ConversationID OpaqueID            `json:"conversation_id"`
	HeadID         OpaqueID            `json:"head_id"`
	Generation     int                 `json:"generation"`
	Owner          OrphanOwner         `json:"owner"`
	ReleaseAction  OrphanReleaseAction `json:"release_action,omitempty"`
	ReleaseAllowed bool                `json:"release_allowed"`
	RemoteOutcome  string              `json:"remote_outcome"`
	Message        string              `json:"message"`
}

type OrphanReleaseCommand struct {
	OrphanInspectRequest
	CommandID OpaqueID `json:"command_id"`
}

// Release is a local ownership resolution, never a provider terminal receipt.
type OrphanReleaseReply struct {
	CommandID         OpaqueID             `json:"command_id"`
	ReceiptID         OpaqueID             `json:"receipt_id"`
	ActionOperationID OpaqueID             `json:"action_operation_id"`
	OperationID       OpaqueID             `json:"operation_id"`
	ConversationID    OpaqueID             `json:"conversation_id"`
	HeadID            OpaqueID             `json:"head_id"`
	Generation        int                  `json:"generation"`
	Outcome           OrphanReleaseOutcome `json:"outcome"`
	RemoteOutcome     string               `json:"remote_outcome"` // unobserved
	CreatedAt         time.Time            `json:"created_at"`
	Message           string               `json:"message"`
}

type OrphanRecovery interface {
	InspectOrphan(context.Context, OrphanInspectRequest) (OrphanInspection, error)
	ReleaseOrphan(context.Context, OrphanReleaseCommand) (OrphanReleaseReply, error)
}
