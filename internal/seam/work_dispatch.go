package seam

import (
	"context"
	"time"
)

// WorkDispatchCommand explicitly qualifies a current head for one accepted
// work origin. Input and binding are loaded from that immutable origin.
type WorkDispatchCommand struct {
	CommandID              OpaqueID               `json:"command_id"`
	WorkOriginID           OpaqueID               `json:"work_origin_id"`
	ProducerRevision       int64                  `json:"producer_revision"`
	Target                 ConversationCoordinate `json:"target"`
	ExpectedConfigRevision uint64                 `json:"expected_config_revision"`
	Stream                 bool                   `json:"stream"`
	ClientCapabilities     ClientCapabilities     `json:"client_capabilities"`
	// Successor coordinates are present only after an exact committed context
	// rollover. Inbox rows remain host-owned and are claimed with admission.
	Sequence            uint64      `json:"sequence,omitempty"`
	PreviousOperationID OpaqueID    `json:"previous_operation_id,omitempty"`
	RolloverCommandID   OpaqueID    `json:"rollover_command_id,omitempty"`
	InboxItems          []OpaqueID  `json:"inbox_items,omitempty"`
	InboxBatch          []InboxItem `json:"inbox_batch,omitempty"`
	// HostInput is the host's own message that opens the next turn of a Jobs
	// task. A successor with no RolloverCommandID is such a turn.
	HostInput string `json:"host_input,omitempty"`
	// Carried opens the turn: what the host had put in the turn before it, which
	// a steer cut off before its request left.
	Carried []InboxItem `json:"carried,omitempty"`
}

// AcceptedWorkOrigin is host-stamped provenance, never authority supplied by a page.
// InvocationID is the child invocation identity for a child origin and the work
// invocation identity for a wake; these are one identity, not two records.
type AcceptedWorkOrigin struct {
	WorkOriginID      OpaqueID `json:"work_origin_id"`
	OriginOperationID OpaqueID `json:"origin_operation_id"`
	InvocationID      OpaqueID `json:"invocation_id"`
	// OriginKind is copied from the validated durable work-origin record. It
	// distinguishes child work from its message producer identity.
	OriginKind string               `json:"origin_kind,omitempty"`
	Producer   WorkProducerIdentity `json:"producer"`
}

// WorkDispatchAdmission is a process-local host capability implemented by the
// conversation authority. A JSON identity is never an implementation of it.
type WorkDispatchAdmission interface {
	MatchesStores(MessageStore, DispatchJournal) bool
	Prepare(context.Context) (SendCommand, *Accepted, error)
	BeginWorkDispatch(context.Context, SendCommand, Accepted) (*Accepted, error)
	RecordWorkDecision(context.Context, SendCommand, Accepted, Outcome) (*WorkAdmissionDecision, *Accepted, error)
}

// WorkSendResult carries the acceptance or refusal of a work send. Replayed
// is true when Accepted is a decision the conversation store had already
// saved for this command (or for the operation that won its decision): this
// send wrote nothing new. SavedPendingDecision is true when Accepted is a
// decision an earlier call left pending and this send saved
// (NoteWorkDecisionSaved): it repeats the earlier observation, but the write
// is this send's.
type WorkSendResult struct {
	Accepted             Accepted `json:"accepted"`
	Replayed             bool     `json:"replayed,omitempty"`
	SavedPendingDecision bool     `json:"saved_pending_decision,omitempty"`
}

// WorkInvocation joins immutable work admission to the existing provider
// lifecycle. State/Active are retained dispatch facts, not proof of liveness.
type WorkInvocation struct {
	InvocationID    OpaqueID            `json:"invocation_id"`
	WorkOriginID    OpaqueID            `json:"work_origin_id"`
	Sequence        uint64              `json:"sequence"`
	Command         WorkDispatchCommand `json:"command"`
	Accepted        Accepted            `json:"accepted"`
	State           string              `json:"state"`
	Active          bool                `json:"active"`
	EffectStartedAt *time.Time          `json:"effect_started_at"`
	TerminalAt      *time.Time          `json:"terminal_at"`
	Result          *Result             `json:"result"`
	CreatedAt       time.Time           `json:"created_at"`
}
