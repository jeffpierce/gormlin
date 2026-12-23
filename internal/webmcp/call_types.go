package webmcp

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Caller is the host-stamped identity of the agent call, taken from the
// execution context by the tool family. A page or an argument cannot change it.
type Caller struct {
	OperationID     seam.OpaqueID
	ConversationID  seam.OpaqueID
	StandingAgentID seam.OpaqueID
	ToolCallID      string
}

// CallRequest is one agent call after the family decoded its arguments.
type CallRequest struct {
	Tool     string
	Input    json.RawMessage // nil means {}
	Expected *seam.BrowserReadContext
	Caller   Caller
	// Progress receives host-authored audit snapshots before any possible page
	// effect. It must not block; the tool layer uses it for immediate Stop.
	Progress func(Audit)
}

// Prepared is a validated call bound to the tab's live context. Execute
// re-checks that the context is still the live one.
type Prepared struct {
	progress func(Audit)
	caller   Caller
	handle   int32
	tabID    string
	context  seam.BrowserReadContext
	origin   string
	url      string // redacted
	frameURL string // as the browser named it; for checkPage only
	private  bool
	tool     toolRec
	input    json.RawMessage
}

// Tool is the prepared call's tool name.
func (p Prepared) Tool() string { return p.tool.tool.Name }

// Handle is the cef handle of the tab the call is bound to.
func (p Prepared) Handle() int32 { return p.handle }

// callPhase is where a call is, guarded by Service.mu.
type callPhase int

const (
	phaseAdmitted   callPhase = iota // reserved; consent not yet settled
	phaseExecuting                   // posting Execute or waiting for its result
	phaseNavigating                  // declarative submit navigated; waiting for the next document
	phaseDocument                    // document_response posted to the next document
)

type eventKind int

const (
	evResult eventKind = iota
	evNavigating
	evInteraction
	evNextDocument
	evOperatorDecline
)

// callEvent is a decoded, validated message for the call's goroutine.
type callEvent struct {
	kind        eventKind
	result      seam.WebMCPPageResult
	interaction seam.WebMCPPageInteraction
	nextContext seam.BrowserReadContext
	nextURL     string
	nextState   seam.WebMCPRegistryState
	nextCause   string
	openID      seam.OpaqueID // evOperatorDecline: the host's interaction id
}

// call is one in-flight tool call. Execute owns its progress, then may transfer
// it to one retained cleanup owner. Inbound/sink/operator only deliver events.
type call struct {
	id             string
	handle         int32
	caller         Caller
	prepared       Prepared
	postCtx        context.Context
	stopPosts      context.CancelFunc
	started        time.Time
	consent        *consentResult
	delivery       seam.WebMCPDelivery // Execute goroutine, then its retained cleanup owner
	resultObserved bool
	contextGone    bool
	deadline       time.Time
	cancelCause    string
	posts          []seam.WebMCPPostReceipt
	executePost    seam.WebMCPPostReceipt

	// Guarded by Service.mu.
	context        seam.BrowserReadContext // the target of the next host-to-page body
	phase          callPhase
	open           *openInteraction
	ingressNext    uint64
	ingressPending map[uint64]struct{}
	ingressChanged chan struct{}
	ingressSealed  bool
	terminal       *pendingTerminal

	events chan callEvent
	term   chan *seam.WebMCPError // first terminal failure, capacity 1
}

// terminate delivers the call's terminal failure once; later ones are dropped
// because the first already decided how the call ends.
func (c *call) terminate(err *seam.WebMCPError) {
	select {
	case c.term <- err:
	default:
	}
}
