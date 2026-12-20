package seam

import "time"

// A heartbeat trigger makes a schedule due when something outside the clock
// says so. Design: sts2-bare docs/DESIGN-gormlin-wake.md, approved by the
// project lead 2026-11-21. The notice does exactly one thing: it sets the
// schedule's NextDueAt to now (or to the end of its floor between firings),
// and the scheduler that already claims clock schedules does the rest.

type HeartbeatTriggerKind string

// HeartbeatTriggerMCPResource fires when the named MCP server reports a change
// to the named resource (notifications/resources/updated for that uri).
const HeartbeatTriggerMCPResource HeartbeatTriggerKind = "mcp_resource"

// HeartbeatTriggerBrowserTab fires when the text of the element matching
// Selector changes in an open browser tab whose URL is URI. Server is empty
// for this kind. The browser wiring observes the tab; the notice carries no
// content, so the woken agent reads the tab itself.
const HeartbeatTriggerBrowserTab HeartbeatTriggerKind = "browser_tab"

// HeartbeatWhileBusy says what a notice does when the schedule's conversation
// already has a turn running or this schedule's last wake is still open.
// The project lead's ruling (2026-11-21): a per-schedule setting, drop by
// default.
type HeartbeatWhileBusy string

const (
	// HeartbeatWhileBusyDrop logs the notice and discards it.
	HeartbeatWhileBusyDrop HeartbeatWhileBusy = "drop"
	// HeartbeatWhileBusyHold makes the schedule due anyway; the existing
	// open-occurrence rule claims it once the running wake resolves.
	HeartbeatWhileBusyHold HeartbeatWhileBusy = "hold"
)

// HeartbeatTriggerDefaultMinGapSeconds is the floor between two firings of
// one schedule when the caller does not set one.
const HeartbeatTriggerDefaultMinGapSeconds int64 = 5

// HeartbeatTriggerMaxMinGapSeconds bounds the floor at one day.
const HeartbeatTriggerMaxMinGapSeconds int64 = 24 * 60 * 60

// HeartbeatTrigger is the third kind of timing, beside IntervalSeconds and
// Cron: a schedule has exactly one of the three. Kind is mcp_resource or
// browser_tab. For mcp_resource, Server is the MCP server's configured name
// (seam.MCPServerConfig.Name) and URI is the resource uri exactly as the
// server lists it; Selector is empty. For browser_tab, Server is empty, URI is
// the watched tab's page URL and Selector is the CSS selector of the element
// whose text is watched. MinGapSeconds is 0..86400 (0 allowed). WhileBusy is
// drop or hold; empty is read as drop.
type HeartbeatTrigger struct {
	Kind          HeartbeatTriggerKind `json:"kind"`
	Server        string               `json:"server"`
	URI           string               `json:"uri"`
	Selector      string               `json:"selector,omitempty"`
	MinGapSeconds int64                `json:"min_gap_seconds"`
	WhileBusy     HeartbeatWhileBusy   `json:"while_busy,omitempty"`
}

// MCPResourceWant is one (server, uri) pair some enabled trigger schedule
// wants the MCP client to be subscribed to.
type MCPResourceWant struct {
	Server string `json:"server"`
	URI    string `json:"uri"`
}

// BrowserTabWant is one (url, selector) pair some enabled browser_tab trigger
// schedule wants the browser wiring to watch.
type BrowserTabWant struct {
	URL      string `json:"url"`
	Selector string `json:"selector"`
}

// MCPResourceUpdate is the one narrow notice shape a trigger fires on. For an
// MCP resource it is the one port out of the MCP client: a server reported
// notifications/resources/updated for URI on the session with this generation.
// For a browser tab Kind is HeartbeatTriggerBrowserTab, Server is empty, URI is
// the watched page's URL and Selector names the watched element. ObservedAt is
// when this host saw the change. Never carries content.
type MCPResourceUpdate struct {
	Kind   HeartbeatTriggerKind `json:"kind,omitempty"`
	Server string               `json:"server"`
	URI    string               `json:"uri"`
	// Selector is set for a browser_tab notice: the watched element's CSS
	// selector, so two watches on one page URL do not fire each other.
	Selector   string    `json:"selector,omitempty"`
	Generation uint64    `json:"generation"`
	ObservedAt time.Time `json:"observed_at"`
}

// MCPResourceSubscriptionState is the MCP client's own account of one wanted
// subscription. State is one of the MCPSubscription* constants; Cause is the
// typed reason when it is not listening.
type MCPResourceSubscriptionState struct {
	Server     string    `json:"server"`
	URI        string    `json:"uri"`
	State      string    `json:"state"`
	Cause      string    `json:"cause,omitempty"`
	Generation uint64    `json:"generation,omitempty"`
	ObservedAt time.Time `json:"observed_at"`
}

const (
	// MCPSubscriptionListening: the server acknowledged the subscription on
	// the current session generation.
	MCPSubscriptionListening = "listening"
	// MCPSubscriptionRequested: asked for, no acknowledgement yet.
	MCPSubscriptionRequested = "requested"
	// MCPSubscriptionNotListening: see Cause.
	MCPSubscriptionNotListening = "not_listening"
)

// Causes for MCPSubscriptionNotListening. A cause the client observed that is
// not one of these is carried as "listen_refused: <safe cause>".
const (
	MCPSubscriptionCauseNotConfigured   = "server_not_configured"
	MCPSubscriptionCauseDisabled        = "server_disabled"
	MCPSubscriptionCauseDisconnected    = "server_disconnected"
	MCPSubscriptionCauseNotOffered      = "subscriptions_not_offered"
	MCPSubscriptionCauseNoAcknowledge   = "no_acknowledgement"
	MCPSubscriptionCauseListenEnded     = "listen_ended"
	MCPSubscriptionCauseResourceUnknown = "resource_not_listed"
)

// HeartbeatFireOutcome is what one notice did to one matching schedule.
type HeartbeatFireOutcome string

const (
	HeartbeatFireFired        HeartbeatFireOutcome = "fired"          // NextDueAt set to now
	HeartbeatFireDeferredGap  HeartbeatFireOutcome = "deferred_gap"   // NextDueAt set to last claim + min gap
	HeartbeatFireCoalesced    HeartbeatFireOutcome = "coalesced"      // already due; nothing changed
	HeartbeatFireDroppedBusy  HeartbeatFireOutcome = "dropped_busy"   // while_busy=drop and the conversation or the schedule's wake is busy
	HeartbeatFireDroppedPause HeartbeatFireOutcome = "dropped_paused" // schedule disabled
)

type HeartbeatFireEntry struct {
	ScheduleID OpaqueID             `json:"schedule_id"`
	Outcome    HeartbeatFireOutcome `json:"outcome"`
	Cause      string               `json:"cause,omitempty"`
	NextDueAt  time.Time            `json:"next_due_at,omitzero"`
}

// HeartbeatFireResult answers one notice. Matched is how many trigger
// schedules named this (server, uri); zero is logged as
// heartbeat.trigger_unmatched.
type HeartbeatFireResult struct {
	Matched int                  `json:"matched"`
	Entries []HeartbeatFireEntry `json:"entries,omitempty"`
}
