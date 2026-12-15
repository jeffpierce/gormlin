package seam

import (
	"context"
	"encoding/json"
	"time"
)

const PolicyParkCheckpointSchema = "gormlin.message.policy-checkpoint.v1"

// PolicyParkPreparation is supplied by the message host before usage admission.
// It is not a page command or part of immutable UsageAttribution. State is the
// message owner's explicitly projected continuation, never a DispatchRequest,
// credential handle, or resolved standing/persona/role instruction snapshot.
type PolicyParkPreparation struct {
	// Borrowed from the dispatch job during admission. Only an actual hold
	// copies these sources, in process, outside the durable checkpoint.
	Command    *SendCommand `json:"-"`
	Accepted   *Accepted    `json:"-"`
	Checkpoint PolicyParkCheckpoint
	Resume     *PolicyParkResume
	Provider   *PolicyProviderContinuation
	// ExistingOnly is stamped by usage on an idempotency read. It prevents
	// creating a missing park after the original admission.
	ExistingOnly bool
}

type PolicyParkCheckpoint struct {
	SchemaVersion    string          `json:"schema_version"`
	OperationID      OpaqueID        `json:"operation_id"`
	PendingAttemptID OpaqueID        `json:"pending_attempt_id"`
	Phase            string          `json:"phase"`
	WorkingRevision  uint64          `json:"working_revision"`
	BoundaryDigest   string          `json:"boundary_digest"`
	State            json.RawMessage `json:"state"`
	// BeforeProviderRequest is true when no provider request of this operation
	// was ever sent: nothing was streamed, no response part exists and no
	// earlier attempt dispatched. This is evidence, not authorization to resume
	// the hold after process restart.
	BeforeProviderRequest bool `json:"before_provider_request"`
}

// PolicyParkView is the body-free Board observation. Policy decisions retain
// their original usage-attempt identity; the checkpoint is a separate host port.
type PolicyParkView struct {
	ParkID          OpaqueID               `json:"park_id"`
	ConversationID  OpaqueID               `json:"conversation_id"`
	StandingAgentID OpaqueID               `json:"standing_agent_id"`
	OperationID     OpaqueID               `json:"operation_id"`
	AttemptID       OpaqueID               `json:"attempt_id"`
	State           string                 `json:"state"`
	Reason          string                 `json:"reason"`
	Revision        uint64                 `json:"revision"`
	CreatedAt       time.Time              `json:"created_at"`
	UpdatedAt       time.Time              `json:"updated_at"`
	RequestPolicy   *RequestPolicyDecision `json:"request_policy,omitempty"`
	TimePolicy      *TimePolicyDecision    `json:"time_policy,omitempty"`
	MoneyPolicy     *MoneyPolicyDecision   `json:"money_policy,omitempty"`
}

type PolicyParkQuery struct {
	OperationID OpaqueID
	After       OpaqueID
	Limit       int
}

type PolicyParkPage struct {
	Items []PolicyParkView `json:"items"`
	// Total counts the exact active scope in this snapshot, before the cursor.
	Total   int64 `json:"total"`
	HasMore bool  `json:"has_more"`
}

type PolicyParkReader interface {
	ReadPolicyParks(context.Context, PolicyParkQuery) (PolicyParkPage, error)
}

// PolicyParkAdmissionWriter is optional on isolated legacy usage stores. The
// production host supplies preparation to this method for each pending boundary.
// A reached ceiling and its checkpoint are committed in ONE usage write.
type PolicyParkAdmissionWriter interface {
	BeginPreparedAttempt(context.Context, UsageAttribution, PolicyParkPreparation) error
}
