// Package palacecitations exposes the Palace citation projection as one tool
// family: the four read actions `forward` (one source memory's outgoing
// postings), `backlinks` (which memories cite one ref), `stats` (one scope's
// built counts) and `drift` (the desired-versus-stored reconciliation, never
// applied).
//
// W-native; no quarry provenance header. Behavioral reference only, nothing
// transplanted: the quarry's internal/agent/tools/palace/palace_citations.go
// exposed its reads over an engine it RESOLVED from an implicit default and
// carried a revision map, ErrStaleCitationRevision and SourcesWithoutMemory in
// its replies. None of that is v1: r52 keeps every scope explicit, the wire
// shape is internal/seam/palace_citations.go's, freshness keys on Generation
// (the Store never notifies a projection), and a whole-view rebuild cannot
// produce a phantom source, so that class of defect is structurally absent
// rather than reimplemented.
//
// contracts/catalog/palace-citations.v1.md is the authority. Its "Wire shape"
// paragraph names this family: "Tool name palace_citations has actions forward,
// backlinks, stats and drift, using the same shapes. Strict JSON decoding,
// bounded payloads, unknown and trailing fields rejected." Its Consumer
// sentences name the same tool, the bridge query and Admin › Memory › Memory
// Bank.
//
// TWO RULES DECIDE EVERYTHING IN THIS PACKAGE, the same two the sibling Palace
// families follow.
//
//  1. Nothing semantic lives here. The 1..16 scope bound, the catalogued-name
//     rule, the positive memory ID, the 50 default and 100 maximum limit
//     (Palace's own page bound, which this contract does not get to exceed —
//     gap 12), the `<database>:<id>` MemoryRef vocabulary, the resolved /
//     dangling / out_of_scope classification and the `not-observed` quarantine
//     token all have exactly one authority — internal/palace's citation
//     projection under that contract — and that stage's own typed cause is what
//     a caller gets. This leaf enforces the strict-decode SHAPE and nothing
//     else. Restating a bound here would create a second definition that can
//     drift and a refusal whose cause is this leaf's guess rather than the
//     projection's fact.
//  2. The reply is carried verbatim. No posting, count, total, Generation,
//     scope entry or freshness value is recomputed, renamed or summarised. A
//     dangling posting stays a posting marked unresolved rather than being
//     dropped, `quarantined` stays the typed `not-observed` string rather than
//     becoming a zero, and `applied` stays false because the projection never
//     writes. A second spelling of any of those is how two surfaces come to
//     disagree about one snapshot.
//
// Ruling 58 puts a family leaf under internal/tools/<family>/ with that family's
// contract owner, which is why this package is here and why nothing in
// internal/tools' core (policy.go, registry.go) or the standingagent package is
// touched by it.
//
// Named split for CLAUDE.md's 300-line bound, at a function boundary and
// carrying this header by reference: request.go (strict decoding and the
// per-action field partition).
package palacecitations

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const FamilyName = "palace_citations"

// resultBound is the same 256 KiB rendered-result bound the other Palace
// families apply. A page that would exceed it refuses rather than being trimmed:
// the reply's own VisibleTotal is the complete visible count beside the returned
// page, and a trimmed page read as a complete posting set is precisely what that
// field exists to prevent.
const resultBound = 256 << 10

// maxArguments bounds the request itself, before any decode. The largest shape
// is a scope of 16 database names plus five scalars.
const maxArguments = 64 << 10

// callBudget is one citations call's deadline. A read may rebuild the whole
// projection over the caller's ViewSet — up to 16 databases, whole-view and
// deterministic — so the budget is generous; it exists so a wedged projection
// cannot hold a tool call open forever, not to express a performance
// expectation.
const callBudget = 2 * time.Minute

// schema is advisory shape for the caller. Every number in it restates a bound
// whose ONE authority is the citation projection (see rule 1 in the package
// header), so the decoder enforces none of them and a value that slips past the
// schema is refused by the projection with the projection's own cause. `limit`
// allows 0 because the projection documents 0 as "use the default" (50), not as
// an empty page.
const schema = `{"type":"object","additionalProperties":false,"required":["action","databases"],"properties":` +
	`{"action":{"type":"string","enum":["forward","backlinks","stats","drift"]},` +
	`"databases":{"type":"array","minItems":1,"maxItems":16,"items":{"type":"string","minLength":1,"maxLength":256}},` +
	`"database":{"type":"string","minLength":1,"maxLength":256},` +
	`"memory_id":{"type":"integer","minimum":1},` +
	`"include_archived":{"type":"boolean"},` +
	`"limit":{"type":"integer","minimum":0,"maximum":100}}}`

type Error struct {
	Code    seam.Code
	Message string
	Cause   error
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Message == "" {
		return string(e.Code)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *Error) Unwrap() error { return e.Cause }

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name: FamilyName,
		Description: "Read the Palace citation projection: the citations a memory's own Subject or Content text spells out, derived from memory text and never persisted. " +
			"Every action requires databases, the explicit scope of at most 16 catalogued names — there is no implicit default target, no wildcard, and nothing enumerates the catalog. " +
			"A citation is the literal reference form <database>:<id>; a reference naming a token that is not a catalogued database is not a citation at all, and a URL authority such as https://prime:165/x is not one either. " +
			"forward takes database (which must be inside databases) and memory_id and returns that source's outgoing postings in first-seen order, Subject before Content. " +
			"backlinks takes database and memory_id naming the TARGET and returns which memories cite it, ordered by database then id, with include_archived controlling whether archived SOURCES appear. " +
			"stats returns the scope's counts: sources, targets, postings, cross_db, dangling, out_of_scope, self_refs_skipped, archived_sources and the typed quarantined value. " +
			"drift returns the desired-versus-stored reconciliation per database plus one cross-database entry, with applied ALWAYS false: this projection reports the diff and never writes an edge. " +
			"limit is 1..100 and 0 means the default of 50; visible_total is the complete visible count beside the returned page, so a short page is never read as the whole set. " +
			"EVERY POSTING CARRIES A resolved FLAG AND EVERY REPLY CARRIES ITS EXACT SCOPE AND GENERATIONS. A well-formed reference to an absent id is a DANGLING posting, kept and marked, so a read reports who cites a ref without asserting the ref exists; a reference to a catalogued database outside this call's scope is counted out_of_scope rather than dangling, because resolving it would mean reading a database the caller did not name. quarantined is the typed value not-observed in v1, never a zero that would assert a clean audit nobody ran. " +
			"An absent, unreadable or catalog-mismatched snapshot refuses with projection_unavailable and is NEVER reported as an empty posting set: an empty success and an unavailable projection are opposite facts. Results are bounded untrusted summaries; memory subjects, bodies and keywords are never returned by these actions.",
		InputSchema: []byte(schema),
	}
}

// Register mounts the family. service may be nil, and every action then refuses
// with ERR-ROUTE-UNAVAILABLE and a named cause rather than returning an empty
// posting set: "this host cannot read citations" and "nothing cites this memory"
// are opposite facts, and the contract refuses to let a caller conclude the
// second from a projection it could not reach.
func Register(registry *tools.Registry, service seam.PalaceCitationsService) {
	if registry != nil {
		registry.RegisterRich(Definition(), Handler(service))
	}
}

func Handler(service seam.PalaceCitationsService) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		action, err := decodeAction(call.Arguments)
		if err != nil {
			return tools.ToolResult{}, err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return tools.ToolResult{}, &Error{Code: seam.CodeCancelled,
				Message: "Palace citations operation was cancelled", Cause: ctxErr}
		}
		query, err := decodeQuery(call.Arguments, action)
		if err != nil {
			return tools.ToolResult{}, err
		}
		workCtx, cancel := context.WithTimeout(ctx, callBudget)
		defer cancel()
		if err := authorize(workCtx, query); err != nil {
			return tools.ToolResult{}, err
		}
		if service == nil {
			return tools.ToolResult{}, unavailable("Palace citations are unavailable on this host")
		}
		reply, callErr := service.QueryCitations(workCtx, query)
		if callErr != nil {
			return tools.ToolResult{}, serviceError(callErr)
		}
		return boundedJSON(citationsResult{Citations: reply, UntrustedData: true})
	}
}

// citationsResult carries the seam reply verbatim (rule 2 in the package
// header). The reply's own UntrustedData field already marks the payload; the
// wrapper repeats the mark at the tool envelope because that is the level a
// tool-calling model reads, and the two can never disagree because neither is
// computed from the other.
type citationsResult struct {
	Citations     seam.PalaceCitationsReply `json:"citations"`
	UntrustedData bool                      `json:"untrusted_data"`
}

func boundedJSON(value any) (tools.ToolResult, error) {
	raw, err := tools.MarshalResult(value)
	if err != nil {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified,
			Message: "Palace citations result could not be encoded", Cause: err}
	}
	if len(raw) > resultBound {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified,
			Message: "Palace citations result exceeds the tool bound; narrow the page with limit or the scope with databases"}
	}
	return tools.JSONResult(value)
}

func invalid(message string) error {
	return &Error{Code: seam.CodeProtocolUnqualified, Message: message}
}

func unavailable(message string) error {
	return &Error{Code: seam.CodeRouteUnavailable, Message: message}
}

// serviceError preserves the projection's OWN typed code and cause. The
// contract's three codes reach the caller as themselves: ERR-PROTOCOL-UNQUALIFIED
// for an unqualified request, ERR-ROUTE-UNAVAILABLE with cause
// projection_unavailable, projection_rebuilding, projection_bound_exceeded or
// projection_view_released, and ERR-GENERATION-STALE with cause
// projection_stale. This leaf classifies nothing it did not decide, so a caller
// can tell a scope that exceeded the entry bound from a database that would not
// load without parsing a message. A cancelled context is reported as cancelled,
// not as a route failure.
func serviceError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: seam.CodeCancelled, Message: "Palace citations operation was cancelled", Cause: err}
	}
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Code != "" {
		return &Error{Code: typed.Code, Message: serviceMessage(typed.Message), Cause: err}
	}
	var typedPtr *seam.TypedError
	if errors.As(err, &typedPtr) && typedPtr != nil && typedPtr.Code != "" {
		return &Error{Code: typedPtr.Code, Message: serviceMessage(typedPtr.Message), Cause: err}
	}
	return &Error{Code: seam.CodeRouteUnavailable, Message: "Palace citations operation failed", Cause: err}
}

func serviceMessage(message string) string {
	if message == "" {
		return "Palace citations operation failed"
	}
	return message
}
