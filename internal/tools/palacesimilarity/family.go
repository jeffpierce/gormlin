// Package palacesimilarity exposes the Palace similarity projection as one tool
// family: the two read actions `neighbors` (one source memory's derived
// neighborhood) and `stats` (one database's built counts).
//
// Gormlin-native; nothing ported. Behavioral reference only, nothing
// transplanted: the earlier implementation's similarity tool exposed
// neighbors and stats over an engine it RESOLVED from an implicit default, and
// its reply carried that index's per-source provenance restamp plus
// StaleVectors/UnknownModel/Phantom counts. None of that is v1: every
// scope is explicit, the wire shape is internal/seam/palace_similarity.go's, one
// built state is one cohort, and the cohort-coverage counts belong to the
// index-coverage projection — read from that projection, never counted a
// second time here.
//
// The similarity contract is the authority. It names this family: "PalaceSimilarityService is query-only, with
// actions `neighbors` and `stats`. Bridge queries
// gormlin.palace.similarity.neighbors.v1 and .stats.v1 and agent tool
// `palace_similarity` with the same two actions call the same port. Strict JSON
// decoding, bounded payloads, explicit catalog-qualified database names, no
// implicit default target, no command_id because there is no command." Its
// "Consumer" paragraph lists this tool by name.
//
// TWO RULES DECIDE EVERYTHING IN THIS PACKAGE, the same two the sibling Palace
// families follow.
//
//  1. Nothing semantic lives here. The positive memory_id, the 1..100 limit and
//     its default of 20, the finite min_score, the freshness vocabulary and its
//     stamped default, the catalogued-database rule, the threshold/top_k/margin
//     policy all have exactly one authority —
//     internal/palace's similarity service and projection under that contract —
//     and that stage's own typed cause is what a caller gets. This leaf enforces
//     the strict-decode SHAPE and nothing else. Restating a bound here would
//     create a second definition that can drift and a refusal whose cause is this
//     leaf's guess rather than the stage's fact.
//  2. The reply is carried verbatim. No score, rank, margin, total, count,
//     Generation, cohort, policy or config revision is recomputed, renamed or
//     summarised. Scores are labeled similarity, never confidence and never
//     relevance, and a second spelling of any of those numbers is how two
//     surfaces come to disagree about one snapshot.
//
// A family leaf lives under internal/tools/<family>/ with that family's
// contract owner, which is why this package is here and why nothing in
// internal/tools' core (policy.go, registry.go) or the standingagent package is
// touched by it.
//
// Named split for the 300-line file limit, at a function boundary and
// carrying this header by reference: request.go (strict decoding and the
// per-action field partition).
package palacesimilarity

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const FamilyName = "palace_similarity"

// resultBound is the same 256 KiB rendered-result bound the other Palace
// families apply. A page that would exceed it refuses rather than being trimmed:
// the reply's own Total is exact before paging, and a trimmed page read as a
// complete neighborhood is precisely what Total exists to prevent.
const resultBound = 256 << 10

// maxArguments bounds the request itself, before any decode.
const maxArguments = 64 << 10

// schema is advisory shape for the caller. Every number in it restates a bound
// whose ONE authority is the similarity service (see rule 1 in the package
// header), so the decoder enforces none of them and a value that slips past the
// schema is refused by the service with the service's own cause. `limit` allows 0
// because the seam documents 0 as "use the default" (20), not as an empty page.
const schema = `{"type":"object","additionalProperties":false,"required":["action"],"properties":` +
	`{"action":{"type":"string","enum":["neighbors","stats"]},` +
	`"database":{"type":"string","maxLength":256},` +
	`"memory_id":{"type":"integer","minimum":1},` +
	`"limit":{"type":"integer","minimum":0,"maximum":100},` +
	`"include_archived":{"type":"boolean"},"min_score":{"type":"number"},` +
	`"reciprocal_only":{"type":"boolean"},` +
	`"freshness":{"type":"string","enum":["current","stamped"]}}}`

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
		Description: "Read the Palace similarity projection: cosine neighborhoods derived from stored embedding vectors. Both actions use the explicitly supplied database, or when omitted the captured personal database, then the captured configured default database. The selected database must exist; nothing enumerates the catalog. " +
			"neighbors takes memory_id (positive) and returns that memory's neighbors with target_id, score, rank, reciprocal and margin, plus the Generation, the cohort the scan ran under, the policy (threshold, top_k, margin, require_reciprocal) and the configuration revision that policy was read at. limit is 1..100 and 0 means the default of 20; include_archived, min_score and reciprocal_only filter at read time. " +
			"stats returns that database's built counts: sources, records, reciprocal, entries, approx_bytes and rebuild_millis. " +
			"freshness is stamped (default: answer from the built Generation and name it) or current (rebuild to the current Generation first, or refuse). " +
			"A neighborhood is MACHINE-DERIVED EVIDENCE with zero authority: nobody asserted it, nothing is written, it is not a graph edge, and a duplicate ruling is the maintenance family's to record through its own command. Scores are SIMILARITY, never calibrated confidence or relevance. " +
			"An empty record list is a successful no-answer for a source that has a vector and no admitted neighbor; an absent, unreadable or catalog-mismatched database refuses with projection_unavailable and is NEVER reported as an empty neighborhood. " +
			"cohort_memories, cohort_archived, other_cohorts and unrecorded_provenance are the index-coverage projection's counts, so an empty compatible cohort reads as an incomplete index rather than as proof that nothing is similar. Results are bounded summaries, never memory bodies, keywords or vector components.",
		InputSchema: []byte(schema),
	}
}

// Register mounts the family. service may be nil, and both actions then refuse
// with ERR-ROUTE-UNAVAILABLE and a named cause rather than returning an empty
// neighborhood: "this host cannot read similarity" and "nothing is similar" are
// opposite facts, and the contract refuses to let a caller conclude the second
// from a projection it could not reach.
func Register(registry *tools.Registry, service seam.PalaceSimilarityService) {
	if registry != nil {
		registry.RegisterRich(Definition(), Handler(service))
	}
}

func Handler(service seam.PalaceSimilarityService) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		action, err := decodeAction(call.Arguments)
		if err != nil {
			return tools.ToolResult{}, err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return tools.ToolResult{}, serviceError(ctxErr)
		}
		switch action {
		case actionNeighbors:
			p, decodeErr := decodeNeighbors(call.Arguments)
			if decodeErr != nil {
				return tools.ToolResult{}, decodeErr
			}
			p.Database = tools.ResolvePalaceDatabase(ctx, p.Database)
			if p.Database == "" {
				return tools.ToolResult{}, invalid("No Palace database was supplied or available as a default")
			}
			req, describeErr := describeNeighbors(p)
			if err := authorize(ctx, req, describeErr); err != nil {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return tools.ToolResult{}, serviceError(ctxErr)
				}
				return tools.ToolResult{}, err
			}
			if service == nil {
				return tools.ToolResult{}, unavailable("Palace similarity is unavailable on this host")
			}
			reply, callErr := service.SimilarityNeighbors(ctx, p.request())
			if ctxErr := ctx.Err(); ctxErr != nil {
				return tools.ToolResult{}, serviceError(ctxErr)
			}
			if callErr != nil {
				return tools.ToolResult{}, serviceError(callErr)
			}
			return boundedJSONContext(ctx, neighborsResult{Neighbors: reply})
		case actionStats:
			p, decodeErr := decodeStats(call.Arguments)
			if decodeErr != nil {
				return tools.ToolResult{}, decodeErr
			}
			p.Database = tools.ResolvePalaceDatabase(ctx, p.Database)
			if p.Database == "" {
				return tools.ToolResult{}, invalid("No Palace database was supplied or available as a default")
			}
			req, describeErr := describeStats(p)
			if err := authorize(ctx, req, describeErr); err != nil {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return tools.ToolResult{}, serviceError(ctxErr)
				}
				return tools.ToolResult{}, err
			}
			if service == nil {
				return tools.ToolResult{}, unavailable("Palace similarity is unavailable on this host")
			}
			reply, callErr := service.SimilarityStats(ctx, p.request())
			if ctxErr := ctx.Err(); ctxErr != nil {
				return tools.ToolResult{}, serviceError(ctxErr)
			}
			if callErr != nil {
				return tools.ToolResult{}, serviceError(callErr)
			}
			return boundedJSONContext(ctx, statsResult{Stats: reply})
		default:
			return tools.ToolResult{}, invalid("action must be neighbors or stats")
		}
	}
}

// neighborsResult and statsResult carry the seam reply verbatim (rule 2 in the
// package header). A state of `empty` on a database that has simply never been
// built is a successful read of that state, not a transport failure, and it is
// returned as such.
type neighborsResult struct {
	Neighbors seam.PalaceSimilarityNeighborsReply `json:"neighbors"`
}

type statsResult struct {
	Stats seam.PalaceSimilarityStatsReply `json:"stats"`
}

// boundedJSONContext avoids publishing a success after the caller ended the
// request, including cancellation while the bounded response was encoded.
func boundedJSONContext(ctx context.Context, value any) (tools.ToolResult, error) {
	if err := ctx.Err(); err != nil {
		return tools.ToolResult{}, serviceError(err)
	}
	result, err := boundedJSON(value)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return tools.ToolResult{}, serviceError(ctxErr)
	}
	return result, err
}

func boundedJSON(value any) (tools.ToolResult, error) {
	raw, err := tools.MarshalResult(value)
	if err != nil {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified,
			Message: "Palace similarity result could not be encoded", Cause: err}
	}
	if len(raw) > resultBound {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified,
			Message: "Palace similarity result exceeds the tool bound; narrow the page with limit"}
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
// for an invalid request or an unqualified database, ERR-GENERATION-STALE with
// cause projection_stale, and ERR-ROUTE-UNAVAILABLE with cause
// projection_rebuilding, projection_unavailable, projection_bound_exceeded or
// projection_view_released. This leaf classifies nothing it did not decide, so a
// caller can distinguish an unavailable projection from a malformed request.
// A caller deadline and an explicit cancellation keep their distinct messages and
// wrapped context causes without inventing a new wire code.
func serviceError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: seam.CodeCancelled, Message: "The caller's deadline expired during Palace similarity", Cause: err}
	}
	if errors.Is(err, context.Canceled) {
		return &Error{Code: seam.CodeCancelled, Message: "Palace similarity operation was cancelled", Cause: err}
	}
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Code != "" {
		return &Error{Code: typed.Code, Message: serviceMessage(typed.Message), Cause: err}
	}
	var typedPtr *seam.TypedError
	if errors.As(err, &typedPtr) && typedPtr != nil && typedPtr.Code != "" {
		return &Error{Code: typedPtr.Code, Message: serviceMessage(typedPtr.Message), Cause: err}
	}
	return &Error{Code: seam.CodeRouteUnavailable, Message: "Palace similarity operation failed", Cause: err}
}

func serviceMessage(message string) string {
	if message == "" {
		return "Palace similarity operation failed"
	}
	return message
}
