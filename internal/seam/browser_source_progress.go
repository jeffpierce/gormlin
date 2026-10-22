package seam

import "time"

// BrowserSourceProgress counts the page reads one accepted agent operation has
// actually completed against the named native target. It is observation, not a
// forecast: SourcesRead only ever grows by an observed qualified read, and
// SourcesTotal is present only when a producer observed a declared source set
// (browser-ownership.v1.md, "No fabricated progress counts").
//
// A read acquires no input lease, so this value never authorizes input, never
// changes owner state, and never decides whether the ownership banner is shown.
// It is a detail of the operation that produced it: OperationID, TargetID and
// Generation are the exact coordinates the count was observed against, and a
// consumer that cannot match them must not present the count.
type BrowserSourceProgress struct {
	OperationID     OpaqueID  `json:"operation_id"`
	StandingAgentID OpaqueID  `json:"standing_agent_id,omitempty"`
	TargetID        string    `json:"target_id"`
	Generation      uint64    `json:"generation"`
	SourcesRead     int       `json:"sources_read"`
	SourcesTotal    *int      `json:"sources_total,omitempty"`
	LatestHost      string    `json:"latest_host,omitempty"`
	ObservedAt      time.Time `json:"observed_at"`
}
