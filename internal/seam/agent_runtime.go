package seam

import "time"

// AgentRuntimeObservation qualifies one host's assignment and active work.
// It never claims exclusivity or activity on another host or conversation.
type AgentRuntimeObservation struct {
	Scope        string                 `json:"scope"`
	ObservedAt   time.Time              `json:"observed_at"`
	Registration *AgentPresenceView     `json:"registration,omitempty"`
	Activity     *AgentActivitySnapshot `json:"activity,omitempty"`
}
