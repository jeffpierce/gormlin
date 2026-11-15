// webmcp_page.go is the one definition of the WebMCP page wire, version 1:
// its message types, body caps and field bounds, and the two Go interfaces
// that carry it. The bodies themselves are in webmcp_page_bodies.go.
//
// Producers and consumers:
//   - The polyfill (internal/browser/webmcpjs) builds every page-to-host body
//     and reads every host-to-page body. It installs only document.modelContext
//     and only in page browsers' main frames.
//   - The renderer and browser-process C (internal/browser/cef shim_webmcp_*)
//     enforce the per-type body caps below, attach the native identity
//     (renderer, context, browser, frame, frame URL) and deliver bodies as
//     opaque strings. C never parses a body.
//   - internal/browser/cef implements WebMCPPagePort and calls WebMCPPageSink.
//   - internal/webmcp (the host service) implements WebMCPPageSink, decodes the
//     bodies into the structs here and validates their fields once, because
//     page script shares the main world with the polyfill and can forge any
//     body the polyfill could send.
//
// The version lives in the native process-message names
// (gormlin.webmcp.in.v1, gormlin.webmcp.out.v1, gormlin.webmcp.undeliverable.v1),
// which leaf A owns in C. The polyfill and the renderer ship in the same binary,
// so bodies carry no version or build field.
//
// Every length bound below is in UTF-16 code units (JavaScript String.length),
// measured on the text as the page or host wrote it, unless it says bytes.
package seam

import (
	"context"
	"time"
)

// Message types. Page to host, the type is the type argument of
// gormlin.webmcp.in.v1 ([renderer_id, context_id, type, body]); the renderer
// refuses any other type, so the host never sees one. Host to page, it is the
// body's "type" field, because gormlin.webmcp.out.v1 has no type argument.
// Each type's body is the struct of the same name in webmcp_page_bodies.go.
const (
	// Page to host.
	WebMCPMsgHello       = "hello"       // WebMCPPageHello
	WebMCPMsgTools       = "tools"       // WebMCPPageTools
	WebMCPMsgRejected    = "rejected"    // WebMCPPageRejected
	WebMCPMsgResult      = "result"      // WebMCPPageResult
	WebMCPMsgNavigating  = "navigating"  // WebMCPPageNavigating
	WebMCPMsgInteraction = "interaction" // WebMCPPageInteraction, and WebMCPHostInteraction back
	// Host to page.
	WebMCPMsgExecute          = "execute"           // WebMCPHostExecute
	WebMCPMsgCancel           = "cancel"            // WebMCPHostCancel
	WebMCPMsgDocumentResponse = "document_response" // WebMCPHostDocumentResponse
)

// Body caps the C channel enforces, in UTF-16 units. A page-to-host body over
// its type's cap makes the native post function throw
// TypeError("Gormlin WebMCP channel refused the message"); nothing is cut.
// Go does not re-measure a body that arrived through C.
const (
	WebMCPMaxSmallBodyUnits  = 4 << 10   // hello, rejected, navigating, interaction
	WebMCPMaxToolsBodyUnits  = 512 << 10 // tools (one full snapshot)
	WebMCPMaxResultBodyUnits = 160 << 10 // result: value cap plus envelope
	WebMCPMaxHostBodyUnits   = 128 << 10 // every host-to-page body
)

// Field bounds. The polyfill enforces the tool bounds when a page registers a
// tool (rejecting the promise and posting "rejected"); the host enforces all of
// them again when it decodes, since page script can bypass the polyfill.
const (
	WebMCPMaxToolsPerDocument     = 64
	WebMCPMaxFormProperties       = 64 // properties synthesized from one form
	WebMCPMaxToolNameUnits        = 128
	WebMCPMaxToolTitleUnits       = 256
	WebMCPMaxToolDescriptionUnits = 4096
	WebMCPMaxInputSchemaUnits     = 32 << 10 // JSON text of input_schema
	WebMCPMaxExposedTo            = 16       // entries in exposed_to
	WebMCPMaxExposedToUnits       = 256      // each exposed_to entry
	WebMCPMaxResultValueUnits     = 128 << 10
	WebMCPMaxDocumentValueUnits   = 32 << 10 // ld+json text of a document response
	WebMCPMaxErrorNameUnits       = 64
	WebMCPMaxErrorMessageUnits    = 1024
	WebMCPMaxCallIDUnits          = 64 // host-minted call_id
	WebMCPMaxInteractionIDUnits   = 64 // page-minted interaction_id
	WebMCPMaxCauseUnits           = 64 // every cause string on the wire
	WebMCPMaxInteractionsPerCall  = 4
	// WebMCPMaxExecuteInputBytes bounds the agent's input object, in UTF-8
	// bytes as the host received it. It fits the host body cap because a UTF-8
	// byte count is never smaller than the UTF-16 unit count.
	WebMCPMaxExecuteInputBytes = 64 << 10
)

// WebMCPPageMessage is one page-to-host message as C delivered it. Handle is
// the cef handle of the tab's browser. Context, FrameURL and the browser id in
// Context are native evidence, never page-supplied. FrameURL is the frame's
// full URL from CEF: the host derives the origin from it and must redact it
// (shell.RedactNavigationURL) before logging or showing it. Type is one of the
// page-to-host WebMCPMsg* types; Body is that type's JSON body, within its cap.
type WebMCPPageMessage struct {
	Handle     int32
	Context    BrowserReadContext
	FrameURL   string
	Type       string
	Body       string
	ReceivedAt time.Time
}

// Causes C reports through WebMCPPageSink.Undeliverable.
const (
	// WebMCPUndeliverableStale: the target context is no longer the frame's
	// live context (reload, navigation, renderer swap).
	WebMCPUndeliverableStale = "stale_context"
	// WebMCPUndeliverableNotInstalled: the context is live but has no polyfill
	// (insecure context, unsupported scheme, or the script table was full).
	WebMCPUndeliverableNotInstalled = "not_installed"
)

// WebMCPPageSink receives the page channel. internal/browser/cef calls it on
// the CEF UI thread, so no method may block: the host service copies the
// message into its own bounded queue or slot and returns. internal/webmcp
// implements it; until one is set, cef logs the traffic and drops it.
//
//   - PageMessage: one admitted page-to-host message.
//   - Undeliverable: a host-to-page Post for callID reached the renderer but no
//     live polyfill took it; cause is a WebMCPUndeliverable* value.
//   - ContextReleased: the renderer released that main-frame context. A result
//     admitted before release still counts; later page observation ends, while
//     any started native dispatch retains its settlement owner.
type WebMCPPageSink interface {
	PageMessage(msg WebMCPPageMessage)
	Undeliverable(handle int32, target BrowserReadContext, callID, cause string)
	ContextReleased(handle int32, target BrowserReadContext)
}

// WebMCPPagePort sends one host-to-page body to the polyfill of exactly the
// target context. internal/browser/cef implements it, adapting its Handle
// type; internal/webmcp is the only caller.
//
// Post returns once the native process message is sent, or fails with a
// *WebMCPPostError carrying delivery evidence. An error does NOT promise that
// nothing was sent. It waits at most 5 s, less if ctx ends first; a started
// native dispatch retains its exact receipt after that wait ends. Never replay
// it. A native browser mismatch refuses before send. Renderer context loss in
// transit is reported asynchronously through WebMCPPageSink.Undeliverable, not
// Post. callID is the body's call_id (≤WebMCPMaxCallIDUnits) and body is at
// most WebMCPMaxHostBodyUnits.
type WebMCPPagePort interface {
	Post(ctx context.Context, handle int32, target BrowserReadContext, callID, body string) error
}

// Post failure/observation codes. Delivery evidence is independent of the code.
const (
	WebMCPPostUnavailable    = "unavailable"     // no host or no live browser for the handle
	WebMCPPostInvalidRequest = "invalid_request" // target context or callID fails its bounds
	WebMCPPostBodyTooLarge   = "body_too_large"  // body over WebMCPMaxHostBodyUnits
	WebMCPPostRendererGone   = "renderer_gone"   // the tab's renderer is fenced as gone
	WebMCPPostClosed         = "closed"          // the host or the browser is closing
	WebMCPPostBusy           = "busy"            // the UI-thread task queue is full
	WebMCPPostTimeout        = "timeout"         // the caller's bounded native wait ended
	WebMCPPostStale          = "stale_context"   // native browser identity refused before send
)

// WebMCPPostError is the only error WebMCPPagePort.Post returns. Receipt is
// present when the dispatch may still settle. Its owner must retain it and the
// same call/context reservation. A receipt is not a new execution opportunity.
type WebMCPPostError struct {
	Code     string
	Handle   int32
	CallID   string
	Delivery WebMCPDelivery
	Receipt  WebMCPPostReceipt
}

func (e *WebMCPPostError) Error() string {
	return "webmcp post: " + e.Code + " delivery=" + string(e.Delivery)
}
