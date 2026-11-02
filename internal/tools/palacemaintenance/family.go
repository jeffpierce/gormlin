// Package palacemaintenance exposes the Palace authority audit and the
// maintenance repair as one tool family: the read action `audit` and the write
// action `repair`.
//
// Two rules decide everything here. Nothing semantic lives in this package: the
// page bound, the mechanical subject derivation and prune_edges' report-only rule
// have one authority, internal/palace's maintenance service, and its typed cause is
// what a caller gets. And the reply is carried verbatim: no count, disposition or
// Generation is recomputed or renamed. repair has one call shape, with no
// dry_run, confirm, digest or backup-receipt arguments; audit is the read-only look
// beforehand. request.go holds the strict decoding.
package palacemaintenance

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const FamilyName = "palace_maintenance"

// resultBound is the same 256 KiB rendered-result bound the other Palace
// families apply. An audit page that would exceed it refuses rather than being
// trimmed: findings are "pages ordered by id exposing total and offset, never
// silently truncated", and a trimmed page read as a complete one is precisely
// the silent truncation that rule forbids.
const resultBound = 256 << 10

// maxArguments bounds the request itself, before any decode.
const maxArguments = 64 << 10

// auditBudget and repairBudget are the two deadlines. An audit rebuilds the
// authority projection over a whole View and reads the coverage projection
// beside it; a repair additionally clones the snapshot and flushes it, so it gets
// the same budget the other byte-owning Palace commands take. They exist so a
// wedged projection cannot hold a tool call open forever, not to express a
// performance expectation.
const (
	auditBudget  = 2 * time.Minute
	repairBudget = 5 * time.Minute
)

// schema is advisory shape for the caller; every bound it restates has its one
// authority in the maintenance service.
const schema = `{"type":"object","additionalProperties":false,"required":["action"],"properties":` +
	`{"action":{"type":"string","enum":["audit","repair"]},` +
	`"database":{"type":"string","minLength":1,"maxLength":256},` +
	`"offset":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":0,"maximum":100},` +
	`"freshness":{"type":"string","enum":["current","stamped"]},"include_rows":{"type":"boolean"},` +
	`"repair_action":{"type":"string","enum":["repair_subjects","prune_edges"]},` +
	`"ids":{"type":"array","minItems":1,"items":{"type":"integer","minimum":1}}}}`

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
		Description: "Audit one Palace database's authority and data findings, and run the gated maintenance repair. Standing-agent calls may omit database to use the captured personal Palace database; outside an agent call, name it. " +
			"audit is a READ that writes nothing and bumps no AccessCount: it returns totals, empty-subject rows with a bounded content preview, the missing-vector count and per-cohort vector stats (read from the index-coverage projection, not counted again), dangling intra-database edges, unclassified relation labels, and the authority findings (excluded count, supersession fork heads, duplicate-collapse outcome, contradiction bundles, write forks) for one named Generation. An empty finding set is success and is NOT the same as an unavailable database. " +
			"repair takes repair_action: repair_subjects fills every EMPTY Subject (or only the listed ids) mechanically from how the memory starts, persists at once and never overwrites a Subject that is already set; prune_edges only REPORTS dangling edges and writes nothing. Run audit first to see what repair would touch. " +
			"Results are bounded summaries, never memory bodies, vectors or credential material.",
		InputSchema: []byte(schema),
	}
}

// Register mounts the family. service may be nil, and both actions then refuse
// with ERR-ROUTE-UNAVAILABLE and a named cause rather than replying: "this host
// cannot audit" and "this database has no findings" are opposite facts, and the
// contract states that an absent or unreadable snapshot "is never an empty
// audit".
func Register(registry *tools.Registry, service seam.PalaceMaintenanceService) {
	if registry != nil {
		registry.RegisterRich(Definition(), Handler(service))
	}
}

func Handler(service seam.PalaceMaintenanceService) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		action, err := decodeAction(call.Arguments)
		if err != nil {
			return tools.ToolResult{}, err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return tools.ToolResult{}, &Error{Code: seam.CodeCancelled,
				Message: "Palace maintenance operation was cancelled", Cause: ctxErr}
		}
		switch action {
		case actionAudit:
			p, decodeErr := decodeAudit(call.Arguments)
			if decodeErr != nil {
				return tools.ToolResult{}, decodeErr
			}
			p.Database = tools.ResolvePalaceDatabase(ctx, p.Database)
			if p.Database == "" {
				return tools.ToolResult{}, invalid("database is required outside a standing-agent call")
			}
			workCtx, cancel := context.WithTimeout(ctx, auditBudget)
			defer cancel()
			req, describeErr := describeAudit(p)
			if err := authorize(workCtx, req, describeErr); err != nil {
				return tools.ToolResult{}, err
			}
			if service == nil {
				return tools.ToolResult{}, unavailable("Palace maintenance is unavailable on this host")
			}
			audit, callErr := service.AuditPalace(workCtx, p.query())
			if callErr != nil {
				return tools.ToolResult{}, serviceError(callErr)
			}
			return boundedJSON(auditResult{Audit: audit})
		case actionRepair:
			p, decodeErr := decodeRepair(call.Arguments)
			if decodeErr != nil {
				return tools.ToolResult{}, decodeErr
			}
			p.Database = tools.ResolvePalaceDatabase(ctx, p.Database)
			if p.Database == "" {
				return tools.ToolResult{}, invalid("database is required outside a standing-agent call")
			}
			// A repair gets its own deadline: it clones and flushes the snapshot.
			workCtx, cancel := context.WithTimeout(ctx, repairBudget)
			defer cancel()
			req, describeErr := describeRepair(p)
			if err := authorize(workCtx, req, describeErr); err != nil {
				return tools.ToolResult{}, err
			}
			if service == nil {
				return tools.ToolResult{}, unavailable("Palace maintenance is unavailable on this host")
			}
			receipt, callErr := service.RepairPalace(workCtx, p.request())
			if callErr != nil {
				return tools.ToolResult{}, serviceError(callErr)
			}
			return boundedJSON(repairResult{Receipt: receipt})
		default:
			return tools.ToolResult{}, invalid("action must be audit or repair")
		}
	}
}

// auditResult and repairResult carry the seam reply verbatim (rule 2 in the
// package header).
type auditResult struct {
	Audit seam.PalaceMaintenanceAudit `json:"audit"`
}

type repairResult struct {
	Receipt seam.PalaceMaintenanceRepairReceipt `json:"receipt"`
}

func boundedJSON(value any) (tools.ToolResult, error) {
	raw, err := tools.MarshalResult(value)
	if err != nil {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified,
			Message: "Palace maintenance result could not be encoded", Cause: err}
	}
	if len(raw) > resultBound {
		return tools.ToolResult{}, &Error{Code: seam.CodeProtocolUnqualified,
			Message: "Palace maintenance result exceeds the tool bound; narrow the page with offset and limit"}
	}
	return tools.JSONResult(value)
}

func invalid(message string) error {
	return &Error{Code: seam.CodeProtocolUnqualified, Message: message}
}

func unavailable(message string) error {
	return &Error{Code: seam.CodeRouteUnavailable, Message: message}
}

// serviceError preserves the service's OWN typed code and cause. The contract's
// codes reach the caller as themselves: ERR-GENERATION-STALE with cause
// projection_stale for a database that moved during the repair,
// ERR-PROTOCOL-UNQUALIFIED for an invalid request, ERR-ROUTE-UNAVAILABLE for an
// absent or unreadable database, and ERR-COMMIT-CONFLICT for a persistence failure.
func serviceError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: seam.CodeCancelled, Message: "Palace maintenance operation was cancelled", Cause: err}
	}
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Code != "" {
		return &Error{Code: typed.Code, Message: serviceMessage(typed.Message), Cause: err}
	}
	var typedPtr *seam.TypedError
	if errors.As(err, &typedPtr) && typedPtr != nil && typedPtr.Code != "" {
		return &Error{Code: typedPtr.Code, Message: serviceMessage(typedPtr.Message), Cause: err}
	}
	return &Error{Code: seam.CodeRouteUnavailable, Message: "Palace maintenance operation failed", Cause: err}
}

func serviceMessage(message string) string {
	if message == "" {
		return "Palace maintenance operation failed"
	}
	return message
}
