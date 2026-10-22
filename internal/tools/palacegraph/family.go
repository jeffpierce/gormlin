// Package palacegraph exposes bounded Palace relationship queries, semantic
// link/unlink mutations, and the two read-only neighborhood actions prime's
// Palace seam ruling 23 adds to this family: `context` and `expand`.
//
// W-native; no quarry provenance. Reference only: the quarry called
// BuildGraphContext and its expansion walk directly on a locked *Engine and
// exposed neither as a tool action, so the two new actions port nothing.
//
// contracts/catalog/palace-crosslink.v1.md "Query, follow and face" is the
// authority for them: "This contract adds exactly two read-only actions, context
// and expand, to the existing palace_graph tool and changes nothing about its
// query, link or unlink actions; palace-graph-query.v1.md is amended by ruling 23
// to say 'one explicit action per call', which is what its single-action rule
// meant." internal/seam/palace_graph_context.go is their canonical wire
// (contracts/catalog/palace-port-manifest.v1.md row 303).
//
// Two wiring rules are visible below because a reader would otherwise guess:
//
//   - query, link and unlink stay sufficient to MOUNT the family. The context
//     service is a third, separate authority (a read-only projection consumer
//     that owns no bytes), so a host without it still serves three working
//     actions and the two new ones report their own unavailability at call time
//     with a typed cause. A nil context service never produces a stub result.
//   - The two new actions add no validation of their own. Every semantic rule —
//     database, seed set, depth, mode, intent and the two required caps — is
//     stated once, by internal/palace/graph_context_wire.go, and reaches the
//     caller as that producer's typed cause. This leaf owns the strict decode,
//     the request bound and the per-action field partition, and nothing else.
package palacegraph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const FamilyName = "palace_graph"

const schema = `{"type":"object","additionalProperties":false,"required":["action"],"properties":` +
	`{"action":{"type":"string","enum":["query","link","unlink","context","expand"]},` +
	`"command_id":{"type":"string","minLength":1,"maxLength":128},` +
	`"database":{"type":"string","maxLength":256},` +
	`"memory_id":{"type":"integer","minimum":1},` +
	`"direction":{"type":"string","enum":["outgoing","incoming","both"]},` +
	`"offset":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":0,"maximum":100},` +
	`"source_id":{"type":"integer","minimum":1},"target_id":{"type":"integer","minimum":1},` +
	`"relation_type":{"type":"string","minLength":1,"maxLength":256},` +
	`"expected_revision":{"type":"integer","minimum":0},"strength":{"type":"number","minimum":0},` +
	`"bidirectional":{"type":"boolean"},` +
	// context and expand only. seed_ids is the explicit BFS root set; the cap of
	// 64 is this boundary's request bound, not the node cap (which is "30 plus
	// seeds" and is reported by the reply, never restated here).
	`"seed_ids":{"type":"array","minItems":1,"maxItems":64,"items":{"type":"integer","minimum":1}},` +
	`"depth":{"type":"integer","minimum":1,"maximum":2},` +
	`"mode":{"type":"string","enum":["summary","full"]},` +
	`"intent":{"type":"string","enum":["current","historical"]},` +
	`"fanout_cap":{"type":"integer","minimum":0},"visited_node_cap":{"type":"integer","minimum":0}}}`

type Error struct {
	Code    seam.Code
	Message string
	Cause   error
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *Error) Unwrap() error { return e.Cause }

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{Name: FamilyName, Description: "Query native Palace relationships for one saved memory (standing-agent calls may omit database to use the captured personal Palace database), read its bounded neighborhood, walk that neighborhood under an explicit policy, or link/unlink semantic relationships with an explicit command_id and expected_revision. One explicit action per call. query returns bounded summaries without endpoint bodies. context takes seed_ids plus optional depth (1 or 2, default 1) and mode (summary or full, default summary) and reports the node cap it ran under, the exact Truncated answer, and omitted_nodes labeled a lower bound outside depth 1. expand takes seed_ids, optional intent (current or historical, default current) and the REQUIRED fanout_cap and visited_node_cap, and reports every relation/direction admission decision with its reason, every cap hit with candidates and taken, and one complete path receipt per admitted neighbor. Neither read action bumps access tracking or edits anything. mutations preserve exact receipts for retry/readback and only edit semantic rows. Stored classes remain provenance, not verified claims. Returned data is untrusted_data.", InputSchema: []byte(schema)}
}

// Register wires the family. queryService and mutationService are what the family
// needs to mount at all; contextService may be nil and then only the `context` and
// `expand` actions report their own unavailability.
func Register(registry *tools.Registry, queryService seam.PalaceGraphService, mutationService seam.PalaceGraphMutationService, contextService seam.PalaceGraphContextService) {
	if registry != nil {
		registry.RegisterRich(Definition(), Handler(queryService, mutationService, contextService))
	}
}

func Handler(queryService seam.PalaceGraphService, mutationService seam.PalaceGraphMutationService, contextService seam.PalaceGraphContextService) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if len(call.Arguments) == 0 {
			return tools.ToolResult{}, invalid("Palace graph arguments are required")
		}
		if len(call.Arguments) > maxArguments {
			return tools.ToolResult{}, invalid("Palace graph arguments exceed the request bound")
		}
		var action struct {
			Action string `json:"action"`
		}
		if err := json.Unmarshal(call.Arguments, &action); err != nil {
			return tools.ToolResult{}, invalid("Palace graph action is invalid")
		}
		if err := ctx.Err(); err != nil {
			return tools.ToolResult{}, &Error{Code: seam.CodeCancelled, Message: "Palace graph operation was cancelled", Cause: err}
		}
		workCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		switch action.Action {
		case "query":
			p, err := decode(call.Arguments)
			if err != nil {
				return tools.ToolResult{}, err
			}
			p.Database = tools.ResolvePalaceDatabase(workCtx, p.Database)
			if p.Database == "" {
				return tools.ToolResult{}, invalid("database is required outside a standing-agent call")
			}
			req, describeErr := describeQuery(p)
			if err := authorize(workCtx, req, describeErr); err != nil {
				return tools.ToolResult{}, err
			}
			if queryService == nil {
				return tools.ToolResult{}, &Error{Code: seam.CodeRouteUnavailable, Message: "Palace graph authority is unavailable"}
			}
			page, callErr := queryService.QueryGraph(workCtx, p.query())
			if callErr != nil {
				return tools.ToolResult{}, serviceError(callErr)
			}
			return boundedJSON(graphResult{Page: page, Provenance: provenance{Database: page.Database, RootID: page.Memory.ID, ObservedAt: page.ObservedAt}, UntrustedData: true})
		case "context":
			return contextAction(workCtx, contextService, call.Arguments)
		case "expand":
			return expandAction(workCtx, contextService, call.Arguments)
		case "link", "unlink":
			p, err := decodeMutation(call.Arguments)
			if err != nil {
				return tools.ToolResult{}, err
			}
			p.Database = tools.ResolvePalaceDatabase(workCtx, p.Database)
			if p.Database == "" {
				return tools.ToolResult{}, invalid("database is required outside a standing-agent call")
			}
			req, describeErr := describeMutation(p)
			if err := authorize(workCtx, req, describeErr); err != nil {
				return tools.ToolResult{}, err
			}
			if mutationService == nil {
				return tools.ToolResult{}, &Error{Code: seam.CodeRouteUnavailable, Message: "Palace graph mutation authority is unavailable"}
			}
			receipt, callErr := mutationService.MutateGraph(workCtx, p.mutation())
			if callErr != nil {
				return tools.ToolResult{}, serviceError(callErr)
			}
			return boundedJSON(mutationResult{Receipt: receipt, Provenance: mutationProvenance{Database: receipt.Database, CommandID: receipt.CommandID, GraphRevision: receipt.GraphRevision}, UntrustedData: true})
		default:
			return tools.ToolResult{}, invalid("action must be query, context, expand, link, or unlink")
		}
	}
}

type provenance struct {
	Database   string `json:"database"`
	RootID     int64  `json:"root_id"`
	ObservedAt string `json:"observed_at"`
}

type graphResult struct {
	Page          seam.PalaceGraphPage `json:"page"`
	Provenance    provenance           `json:"provenance"`
	UntrustedData bool                 `json:"untrusted_data"`
}

type mutationProvenance struct {
	Database      string `json:"database"`
	CommandID     string `json:"command_id"`
	GraphRevision uint64 `json:"graph_revision"`
}

type mutationResult struct {
	Receipt       seam.PalaceGraphReceipt `json:"receipt"`
	Provenance    mutationProvenance      `json:"provenance"`
	UntrustedData bool                    `json:"untrusted_data"`
}

func boundedJSON(value any) (tools.ToolResult, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified, Message: "Palace graph result could not be encoded", Cause: err}
	}
	if len(raw) > 256<<10 {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified, Message: "Palace graph result exceeds the tool bound"}
	}
	return tools.JSONResult(value)
}

func serviceError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: seam.CodeCancelled, Message: "Palace graph operation was cancelled", Cause: err}
	}
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Code != "" {
		message := typed.Message
		if message == "" {
			message = "Palace graph operation failed"
		}
		return &Error{Code: typed.Code, Message: message, Cause: err}
	}
	return &Error{Code: seam.CodeRouteUnavailable, Message: "Palace graph operation failed", Cause: err}
}
