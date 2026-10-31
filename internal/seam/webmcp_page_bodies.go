package seam

import "encoding/json"

// The page wire v1 bodies (see webmcp_page.go for producers, consumers and
// units). Page-to-host bodies arrive as WebMCPPageMessage.Body for the type
// named in WebMCPPageMessage.Type; host-to-page bodies carry their own type.

// WebMCPToolKind says how a tool was registered.
type WebMCPToolKind string

const (
	WebMCPToolImperative  WebMCPToolKind = "imperative"  // document.modelContext.registerTool
	WebMCPToolDeclarative WebMCPToolKind = "declarative" // form[toolname][tooldescription]
)

// WebMCPToolAnnotations are the page's own claims (readOnlyHint,
// untrustedContentHint, consequentialHint, debugging), each false unless the
// page set it to true. The host lets them tighten consent, never loosen it.
type WebMCPToolAnnotations struct {
	ReadOnly         bool `json:"read_only"`
	UntrustedContent bool `json:"untrusted_content"`
	Consequential    bool `json:"consequential"`
	Debugging        bool `json:"debugging"`
}

// WebMCPPageTool is one tool in a "tools" snapshot. Every field is page-authored.
//   - Name: 1..128 units, no control characters, unique in the document.
//   - Title: optional, ≤256. Description: required, 1..4096.
//   - InputSchema: always a JSON object, ≤32 Ki units; {} when the page gave
//     none. A declarative tool's schema is synthesized from its form.
//   - Autosubmit: declarative only, the form's toolautosubmit attribute.
//   - ExposedTo: imperative only, registerTool's options.exposedTo, ≤16
//     entries of ≤256 units each. Carried for display; the host enforces nothing
//     from it.
type WebMCPPageTool struct {
	Name        string                `json:"name"`
	Title       string                `json:"title,omitempty"`
	Description string                `json:"description"`
	InputSchema json.RawMessage       `json:"input_schema"`
	Annotations WebMCPToolAnnotations `json:"annotations"`
	Kind        WebMCPToolKind        `json:"kind"`
	Autosubmit  bool                  `json:"autosubmit,omitempty"`
	ExposedTo   []string              `json:"exposed_to,omitempty"`
}

// WebMCPPageHello is the first body a new context posts. Secure is the page's
// isSecureContext; when false the polyfill defined nothing and posts nothing
// else.
type WebMCPPageHello struct {
	Secure bool `json:"secure"`
}

// WebMCPPageTools is a full snapshot of the document's tools. Seq starts at 1
// per context and increases with every snapshot; the host keeps only the
// highest seq it has seen. The polyfill posts at most 10 snapshots a second
// and at most WebMCPMaxToolsPerDocument tools.
type WebMCPPageTools struct {
	Seq   int64            `json:"seq"`
	Tools []WebMCPPageTool `json:"tools"`
}

// Causes the polyfill reports in a "rejected" body. A tool that would push the
// snapshot over WebMCPMaxToolsBodyUnits is rejected as snapshot_full.
const (
	WebMCPRejectNameInvalid        = "name_invalid"
	WebMCPRejectNameDuplicate      = "name_duplicate"
	WebMCPRejectDescriptionInvalid = "description_invalid"
	WebMCPRejectTitleTooLong       = "title_too_long"
	WebMCPRejectSchemaInvalid      = "input_schema_invalid"
	WebMCPRejectSchemaTooLarge     = "input_schema_too_large"
	WebMCPRejectExecuteMissing     = "execute_not_function"
	WebMCPRejectExposedToInvalid   = "exposed_to_invalid"
	WebMCPRejectToolsFull          = "tools_full"
	WebMCPRejectPropertiesFull     = "form_properties_full"
	WebMCPRejectSnapshotFull       = "snapshot_full"
)

// WebMCPPageRejected reports one tool the polyfill refused. Name is the
// page's name clipped to 128 units (it may be the invalid part).
type WebMCPPageRejected struct {
	Kind  WebMCPToolKind `json:"kind"`
	Name  string         `json:"name"`
	Cause string         `json:"cause"`
}

// WebMCPDeclarativeOutcome is how a declarative call ended on the page.
type WebMCPDeclarativeOutcome string

const (
	// WebMCPDeclarativeResponded: the page called event.respondWith; Value is
	// the awaited value.
	WebMCPDeclarativeResponded WebMCPDeclarativeOutcome = "responded"
	// WebMCPDeclarativeAwaitingSubmit: no toolautosubmit; the fields are filled,
	// the submit button is focused and Value is null.
	WebMCPDeclarativeAwaitingSubmit WebMCPDeclarativeOutcome = "awaiting_user_submit"
	// WebMCPDeclarativeDocument: the reply of the next document to a
	// document_response, sent once that document reaches DOMContentLoaded.
	// Value is its first script[type=application/ld+json] parsed and
	// re-serialized (≤32 Ki units), or null when it has none; text that does
	// not parse is an error result named SyntaxError. The host takes that
	// document's path and title from native evidence, not from the page.
	WebMCPDeclarativeDocument WebMCPDeclarativeOutcome = "document"
)

// WebMCPPageError is a page-side failure: the exception's name (≤64 units)
// and message (≤1024), both clipped by the polyfill. The polyfill's own
// failures use DOMException names: DataCloneError (value not serializable),
// QuotaExceededError with message "result_too_large", InvalidStateError,
// NotAllowedError (interaction declined), AbortError (cancel or "page_reset"),
// NotFoundError (no tool by that name).
type WebMCPPageError struct {
	Name    string `json:"name"`
	Message string `json:"message"`
}

// WebMCPPageResult settles one host call. Exactly one of Value (OK) and Error
// (!OK) is present. Value is the page's result as raw JSON, embedded rather
// than string-escaped so the C cap stays predictable: undefined becomes null, a
// string stays a JSON string, an object passes through. Value is at most
// WebMCPMaxResultValueUnits; larger fails page-side as QuotaExceededError.
// Declarative is set only for a declarative tool's call.
type WebMCPPageResult struct {
	CallID      string                   `json:"call_id"`
	OK          bool                     `json:"ok"`
	Declarative WebMCPDeclarativeOutcome `json:"declarative,omitempty"`
	Value       json.RawMessage          `json:"value,omitempty"`
	Error       *WebMCPPageError         `json:"error,omitempty"`
}

// WebMCPPageNavigating says a declarative autosubmit started a navigation
// instead of responding; the host then asks the next document on the tab for
// a document_response.
type WebMCPPageNavigating struct {
	CallID string `json:"call_id"`
}

// Interaction phases a page posts.
const (
	WebMCPInteractionRequest = "request" // options.requestUserInteraction was called
	WebMCPInteractionEnd     = "end"     // its callback settled (OK says how)
)

// WebMCPPageInteraction is posted by options.requestUserInteraction during an
// executing call. InteractionID is minted by the polyfill, unique within the
// call, ≤64 units; it is not the host's operator-facing interaction id. OK is
// present only on "end": true when the callback fulfilled. A callback that
// settles after the host declined posts nothing.
type WebMCPPageInteraction struct {
	CallID        string `json:"call_id"`
	InteractionID string `json:"interaction_id"`
	Phase         string `json:"phase"`
	OK            *bool  `json:"ok,omitempty"`
}

// WebMCPHostExecute runs one tool. Input is the agent's JSON object
// (≤WebMCPMaxExecuteInputBytes). The polyfill passes it to execute with
// Object.freeze({signal, requestUserInteraction}) for an imperative tool, or
// fills the form for a declarative one.
type WebMCPHostExecute struct {
	Type   string          `json:"type"`
	CallID string          `json:"call_id"`
	Name   string          `json:"name"`
	Input  json.RawMessage `json:"input"`
}

// Causes the host sends in a cancel. The polyfill aborts the call's signal
// with an AbortError carrying the cause; it does not interpret it.
const (
	WebMCPCancelOperation  = "operation_cancelled"
	WebMCPCancelDeadline   = "execute_deadline"
	WebMCPCancelNavigation = "navigation_response_deadline"
)

// WebMCPHostCancel ends one call page-side.
type WebMCPHostCancel struct {
	Type   string `json:"type"`
	CallID string `json:"call_id"`
	Cause  string `json:"cause"`
}

// Interaction decisions the host sends, and the causes that go with them.
const (
	WebMCPInteractionOpen     = "open"     // the page runs the callback
	WebMCPInteractionRefused  = "refused"  // admission failed; promise rejects NotAllowedError
	WebMCPInteractionDeclined = "declined" // closed early; promise rejects NotAllowedError

	WebMCPInteractionNoCall   = "no_executing_call"    // refused
	WebMCPInteractionTabBusy  = "interaction_open"     // refused: one already open on the tab
	WebMCPInteractionCallFull = "interactions_full"    // refused: 4 already in this call
	WebMCPInteractionOperator = "operator_declined"    // declined
	WebMCPInteractionTimeout  = "interaction_deadline" // declined: 300 s passed
)

// WebMCPHostInteraction answers a page's interaction request or closes it.
// Cause is absent with "open".
type WebMCPHostInteraction struct {
	Type          string `json:"type"`
	CallID        string `json:"call_id"`
	InteractionID string `json:"interaction_id"`
	Decision      string `json:"decision"`
	Cause         string `json:"cause,omitempty"`
}

// WebMCPHostDocumentResponse asks the document that loaded after a
// "navigating" call for its WebMCPDeclarativeDocument result.
type WebMCPHostDocumentResponse struct {
	Type   string `json:"type"`
	CallID string `json:"call_id"`
}
