package seam

// TranscriptSourceKind is deliberately narrower than a generic author role.
// The host may call an input human-authored only when local-gui principal
// evidence was retained; every other non-human source remains automated.
type TranscriptSourceKind string

const (
	TranscriptSourceHuman     TranscriptSourceKind = "human"
	TranscriptSourceHeartbeat TranscriptSourceKind = "heartbeat"
	TranscriptSourceAutomated TranscriptSourceKind = "automated"
	TranscriptSourceUnknown   TranscriptSourceKind = "unknown"
)

// TranscriptProvenance is the sanitized source projection exposed to the
// transcript surface. Raw origin JSON, endpoint details, and input bodies
// stay inside the conversation authority.
type TranscriptProvenance struct {
	Kind TranscriptSourceKind `json:"kind"`
	// PrincipalID is exposed only as an opaque identity so the shell can say
	// "You" for the viewer's exact local endpoint and "Human" otherwise.
	PrincipalID        OpaqueID `json:"principal_id,omitempty"`
	ProducerKind       string   `json:"producer_kind,omitempty"`
	ProducerResourceID OpaqueID `json:"producer_resource_id,omitempty"`
	WorkOriginID       OpaqueID `json:"work_origin_id,omitempty"`
	StandingAgentID    OpaqueID `json:"standing_agent_id,omitempty"`
	ConversationID     OpaqueID `json:"conversation_id,omitempty"`
}
