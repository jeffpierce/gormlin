// Package palacecitations exposes the Palace citation projection as one tool
// family: the read actions `forward` (one source memory's outgoing
// postings), `backlinks` (which memories cite one ref), `stats` (one scope's
// built counts) and `drift` (the desired-versus-stored reconciliation, never
// applied), and `dangling` (source citations to missing targets).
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
// The tool uses the same wire shape as the bridge query and Memory Bank.
// The per-action decoder rejects unknown or trailing fields and bounds payloads.
//
// TWO RULES DECIDE EVERYTHING IN THIS PACKAGE, the same two the sibling Palace
// families follow.
//
//  1. Nothing semantic lives here. The scope bound, the catalogued-name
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
// is a scope of up to 256 database names plus five scalars.
const maxArguments = 64 << 10

// schema is advisory shape for the caller. Every number in it restates a bound
// whose ONE authority is the citation projection (see rule 1 in the package
// header), so the decoder enforces none of them and a value that slips past the
// schema is refused by the projection with the projection's own cause. `limit`
// allows 0 because the projection documents 0 as "use the default" (50), not as
// an empty page.
const schema = `{"type":"object","additionalProperties":false,"required":["action","databases"],"properties":` +
	`{"action":{"type":"string","enum":["forward","backlinks","stats","drift","dangling","repair"]},` +
	`"databases":{"type":"array","minItems":1,"maxItems":256,"items":{"type":"string","minLength":1,"maxLength":256}},` +
	`"database":{"type":"string","minLength":1,"maxLength":256},` +
	`"memory_id":{"type":"integer","minimum":1},` +
	`"include_archived":{"type":"boolean"},` +
	`"dry_run":{"type":"boolean"},` +
	`"confirm":{"type":"boolean"},` +
	`"cursor":{"type":"string","maxLength":4096,"description":"Opaque next_cursor from the same query"},` +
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
		Description: "Read the citations memories write in their subject or content as <database>:<id> (for example notes:42). Only names of existing databases count; URLs do not. " +
			"Every action needs databases: the databases to read; every catalogued database may be named in one call. " +
			"forward takes database (one of databases) and memory_id and lists what that memory cites, subject first. backlinks takes database and memory_id and lists the memories that cite it; include_archived adds archived citers. " +
			"stats counts sources, targets, postings, cross_db, dangling, out_of_scope, self_refs_skipped, archived_sources and quarantined (not measured yet). drift shows how written citations differ from stored edges and returns whole-scope missing_total and extra_total per database on every page; it never writes. dangling lists the source and missing target of each confirmed dangling citation; unchecked references are not listed, but each page counts them in out_of_scope. " +
			"Memory saves, edits and deletes keep citation edges (relation references, class citation; a crosslink across databases) in step on their own. " +
			"repair backfills those edges for every memory in databases: dry_run (default true) only counts created, removed and dangling per database; to write, pass dry_run false and confirm true. A second apply creates 0. " +
			"forward, backlinks, drift and dangling take limit 1-100 (0 = default 50) and cursor. Follow next_cursor with the same query until it is absent. If the projection changes, restart without a cursor. visible_total is the full count for posting lists. " +
			"Each posting has resolution: resolved, dangling (the cited id does not exist) or out_of_scope (its database was not in databases, so it was not checked). Replies contain no memory text.",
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
		if action == actionRepair {
			return handleRepair(ctx, call.Arguments, service)
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return tools.ToolResult{}, &Error{Code: seam.CodeCancelled,
				Message: "Palace citations operation was cancelled", Cause: ctxErr}
		}
		query, err := decodeQuery(call.Arguments, action)
		if err != nil {
			return tools.ToolResult{}, err
		}
		workCtx := ctx // no time limit: the call runs until it finishes or is stopped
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
// header).
type citationsResult struct {
	UntrustedData bool                      `json:"untrusted_data"`
	Citations     seam.PalaceCitationsReply `json:"citations"`
}

func boundedJSON(value any) (tools.ToolResult, error) {
	raw, err := tools.MarshalResult(value)
	if err != nil {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified,
			Message: "Palace citations result could not be encoded", Cause: err}
	}
	if len(raw) > resultBound {
		message := "Palace citations result exceeds the tool byte limit; narrow the scope with databases."
		if query, ok := value.(citationsResult); ok && query.Citations.Action != actionStats {
			message = "Palace citations result exceeds the tool byte limit; use a smaller limit or fewer databases."
		}
		return tools.ToolResult{}, &Error{Code: seam.CodeCitationSizeLimit, Message: message, Cause: seam.TypedError{
			Code: seam.CodeCitationSizeLimit, Phase: seam.PhaseValidation,
			Retryability: seam.RetryAfterUserAction, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
			Presentation: seam.PresentationUserAction, Message: message,
			UnderlyingCause: seam.UnderlyingCause{Source: FamilyName, Type: "citation_result_size_limit"},
		}}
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
// projection reports request, availability, size and stale-generation failures
// with their own codes, rather than asking a caller to parse text. This leaf classifies nothing it did not decide, so a caller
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
