// Package palacecrosslink exposes the Palace cross-database crosslink surface as
// one tool family: the two read actions (query, follow) and the two write actions
// (link, unlink).
//
// W-native; no quarry provenance. Reference only: the quarry's MCP server exposed
// no cross-database tool at all, so nothing here is a port.
//
// contracts/catalog/palace-crosslink.v1.md "Query, follow and face" is the
// authority: "Tool palace_crosslink has actions query, follow, link and unlink.
// … Strict decoding rejects unknown and trailing fields, and mutation requests
// omit query fields. Tool output is bounded typed data marked untrusted_data with
// exact database and revision provenance, not a background export or a substitute
// index. Required service composition is direct at compile time; no alternate
// store writer and no SQLite graph mirror."
//
// Prime's phase-2c ruling 58 puts a family leaf under internal/tools/<family>/
// with that family's contract owner, which is why this package exists here and
// why nothing in internal/tools' core (policy.go, registry.go) or the
// standingagent package is touched by it.
package palacecrosslink

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const FamilyName = "palace_crosslink"

// resultBound is the same 256 KiB bound the other Palace families apply to a
// rendered result. A page that would exceed it refuses rather than being trimmed,
// because a trimmed page read as a complete one is the failure the exact Total
// field exists to prevent.
const resultBound = 256 << 10

const schema = `{"type":"object","additionalProperties":false,"required":["action"],"properties":` +
	`{"action":{"type":"string","enum":["query","follow","link","unlink"]},` +
	`"database":{"type":"string","minLength":1,"maxLength":256},` +
	`"memory_id":{"type":"integer","minimum":1},` +
	`"databases":{"type":"array","minItems":1,"maxItems":16,"items":{"type":"string","minLength":1,"maxLength":256}},` +
	`"offset":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":0,"maximum":100},` +
	`"command_id":{"type":"string","minLength":1,"maxLength":128},` +
	`"source_db":{"type":"string","minLength":1,"maxLength":256},"source_id":{"type":"integer","minimum":1},` +
	`"target_db":{"type":"string","minLength":1,"maxLength":256},"target_id":{"type":"integer","minimum":1},` +
	`"relation_type":{"type":"string","minLength":1,"maxLength":256},"class":{"type":"integer"},` +
	`"strength":{"type":"number","minimum":0},"bidirectional":{"type":"boolean"},` +
	`"expected_revision":{"type":"integer","minimum":0}}}`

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
		Description: "Read and edit Palace crosslinks: relationships between memories in two DIFFERENT databases. " +
			"query lists the crosslinks incident to one memory in one database; a standing-agent call may omit database to use its captured personal Palace database, and query resolves no foreign endpoint. " +
			"follow additionally resolves endpoints, but only inside the databases you name explicitly in databases (at most 16); " +
			"an endpoint in a database you did not name is reported out_of_scope, and one whose database was read but whose memory is gone is reported missing. " +
			"link and unlink require a new command_id and the exact expected_revision from a prior read, name one exact tuple (source_db, source_id, target_db, target_id, relation_type, class), " +
			"accept the semantic class only, and refuse a same-database edge — same-database relationships belong to palace_graph. " +
			"Retry an uncertain mutation with its unchanged command_id and payload to read the same receipt back. " +
			"A stored class is provenance, not a verified claim. Results are bounded untrusted summaries with exact database and crosslink-revision provenance, never memory bodies.",
		InputSchema: []byte(schema),
	}
}

// Register wires the family. Required service composition is direct at compile
// time: the reader and the writer are two named services, and there is no
// alternate store writer.
func Register(registry *tools.Registry, queryService seam.PalaceCrosslinkQueryService, mutationService seam.PalaceCrosslinkMutationService) {
	if registry != nil {
		registry.RegisterRich(Definition(), Handler(queryService, mutationService))
	}
}

func Handler(queryService seam.PalaceCrosslinkQueryService, mutationService seam.PalaceCrosslinkMutationService) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		p, err := decode(call.Arguments)
		if err != nil {
			return tools.ToolResult{}, err
		}
		if err := ctx.Err(); err != nil {
			return tools.ToolResult{}, &Error{Code: seam.CodeCancelled,
				Message: "Palace crosslink operation was cancelled", Cause: err}
		}
		if p.Action == "query" && p.Database == nil {
			if database := tools.PersonalPalaceDatabase(ctx); database != "" {
				p.Database = &database
			}
			if p.Database == nil {
				return tools.ToolResult{}, invalid("database is required outside a standing-agent call")
			}
			if err := p.admitQuery(false); err != nil {
				return tools.ToolResult{}, err
			}
		}
		if err := authorize(ctx, p); err != nil {
			return tools.ToolResult{}, err
		}
		// Read and write are separately available: a face that has the reader but
		// not the writer reports the writer unavailable on a mutation instead of
		// failing every action, which is the contract's per-block degradation.
		switch p.Action {
		case "query":
			if queryService == nil {
				return tools.ToolResult{}, unavailable("Palace crosslink reads are unavailable")
			}
			page, callErr := queryService.QueryCrosslinks(ctx, p.query())
			if callErr != nil {
				return tools.ToolResult{}, serviceError(callErr)
			}
			return boundedJSON(queryResult{Page: page, UntrustedData: true})
		case "follow":
			if queryService == nil {
				return tools.ToolResult{}, unavailable("Palace crosslink reads are unavailable")
			}
			page, callErr := queryService.FollowCrosslinks(ctx, p.follow())
			if callErr != nil {
				return tools.ToolResult{}, serviceError(callErr)
			}
			return boundedJSON(followResult{Page: page, UntrustedData: true})
		case "link", "unlink":
			if mutationService == nil {
				return tools.ToolResult{}, unavailable("Palace crosslink editing is unavailable")
			}
			// A mutation gets its own deadline: a link flushes the catalog file,
			// and a caller's cancelled context must not leave the commit ambiguous
			// without a receipt to retry against.
			workCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			receipt, callErr := mutationService.MutateCrosslink(workCtx, p.mutation())
			if callErr != nil {
				return tools.ToolResult{}, serviceError(callErr)
			}
			return boundedJSON(receiptResult{Receipt: receipt, UntrustedData: true})
		default:
			return tools.ToolResult{}, invalid("action must be query, follow, link, or unlink")
		}
	}
}

type queryResult struct {
	Page          seam.PalaceCrosslinkPage `json:"page"`
	UntrustedData bool                     `json:"untrusted_data"`
}

type followResult struct {
	Page          seam.PalaceCrosslinkFollowPage `json:"page"`
	UntrustedData bool                           `json:"untrusted_data"`
}

type receiptResult struct {
	Receipt       seam.PalaceCrosslinkReceipt `json:"receipt"`
	UntrustedData bool                        `json:"untrusted_data"`
}

func boundedJSON(value any) (tools.ToolResult, error) {
	raw, err := tools.MarshalResult(value)
	if err != nil {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified,
			Message: "Palace crosslink result could not be encoded", Cause: err}
	}
	if len(raw) > resultBound {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified,
			Message: "Palace crosslink result exceeds the tool bound"}
	}
	return tools.JSONResult(value)
}

func invalid(message string) error {
	return &Error{Code: seam.CodeProtocolUnqualified, Message: message}
}

func unavailable(message string) error {
	return &Error{Code: seam.CodeRouteUnavailable, Message: message}
}

// serviceError preserves the service's own typed code and cause. A cancelled
// context is reported as cancelled rather than as a route failure, so a caller
// knows whether to retry the same command_id.
func serviceError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: seam.CodeCancelled, Message: "Palace crosslink operation was cancelled", Cause: err}
	}
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Code != "" {
		return &Error{Code: typed.Code, Message: serviceMessage(typed.Message), Cause: err}
	}
	var typedPtr *seam.TypedError
	if errors.As(err, &typedPtr) && typedPtr != nil && typedPtr.Code != "" {
		return &Error{Code: typedPtr.Code, Message: serviceMessage(typedPtr.Message), Cause: err}
	}
	return &Error{Code: seam.CodeRouteUnavailable, Message: "Palace crosslink operation failed", Cause: err}
}

func serviceMessage(message string) string {
	if message == "" {
		return "Palace crosslink operation failed"
	}
	return message
}
